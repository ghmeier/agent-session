// Package enrollment separates a trusted setup credential from the proof a
// running cloud session can present. The transport authenticates the device ID.
package enrollment

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	Lifetime = 24 * time.Hour
	prefix   = "ase-cloud-v1."
)

var (
	validName  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,40}$`)
	validID    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	errInvalid = errors.New("invalid cloud setup credential")
)

// ValidateName excludes the CLI help switches so every credential can be
// revoked with "ase device revoke <name>".
func ValidateName(name string) error {
	if !validName.MatchString(name) || name == "--help" || name == "-h" {
		return errors.New("choose an environment name of 1–40 letters, digits, underscores or hyphens, excluding -h and --help")
	}
	return nil
}

// Grant contains public data only. Key identifies one generation of Name.
type Grant struct {
	Name    string   `json:"name"`
	Key     string   `json:"key"`
	Hubs    []string `json:"hubs"`
	Revoked bool     `json:"revoked,omitempty"`
}

func (g Grant) Valid() bool {
	if ValidateName(g.Name) != nil || !validID.MatchString(g.Key) || len(g.Hubs) == 0 || len(g.Hubs) > 32 {
		return false
	}
	for i, id := range g.Hubs {
		if !validID.MatchString(id) || slices.Contains(g.Hubs[:i], id) {
			return false
		}
	}
	return true
}

// IsCredential tells a cloud credential from the code that pairs any device.
func IsCredential(code string) bool { return strings.HasPrefix(strings.TrimSpace(code), prefix) }

type Places struct {
	Relay     string
	Addresses map[string][]string `json:",omitempty"`
}

type credential struct {
	Grant Grant
	Places
	Seed []byte
}

func Issue(name string, places Places, hubs []string) (Grant, string, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Grant{}, "", err
	}
	g := Grant{Name: name, Key: hex.EncodeToString(public), Hubs: hubs}
	if !g.Valid() {
		return Grant{}, "", errors.New("use a name of 1–40 letters, digits, underscores or hyphens and at most 32 hubs")
	}
	data, err := json.Marshal(credential{g, places, private.Seed()})
	return g, prefix + base64.RawURLEncoding.EncodeToString(data), err
}

type Proof struct {
	Key       string `json:"key"`
	Issued    int64  `json:"issued"`
	Signature []byte `json:"signature"`
}

func (p Proof) Expires() time.Time { return time.Unix(p.Issued, 0).UTC().Add(Lifetime) }

func (p Proof) message(device string) []byte {
	return []byte(fmt.Sprintf("ase-cloud-v1\n%s\n%s\n%d", p.Key, device, p.Issued))
}

func (g Grant) Accepts(hub, device string, p Proof, now time.Time) bool {
	if g.Revoked || g.Key != p.Key || !g.Valid() || !slices.Contains(g.Hubs, hub) || !validID.MatchString(device) ||
		p.Issued > now.Add(time.Minute).Unix() || p.Issued <= now.Add(-Lifetime).Unix() {
		return false
	}
	key, _ := hex.DecodeString(g.Key)
	return ed25519.Verify(key, p.message(device), p.Signature)
}

// Ticket is all that remains on the machine besides its own transport key.
type Ticket struct {
	Grant Grant
	Places
	Device string
	Proof  Proof
}

func Prepare(code, device string, now time.Time) (Ticket, error) {
	encoded, ok := strings.CutPrefix(strings.TrimSpace(code), prefix)
	if !ok || !validID.MatchString(device) {
		return Ticket{}, errInvalid
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	var c credential
	if err != nil || json.Unmarshal(data, &c) != nil || !c.Grant.Valid() || c.Grant.Revoked || len(c.Seed) != ed25519.SeedSize {
		return Ticket{}, errInvalid
	}
	key := ed25519.NewKeyFromSeed(c.Seed)
	if hex.EncodeToString(key.Public().(ed25519.PublicKey)) != c.Grant.Key {
		return Ticket{}, errInvalid
	}
	proof := Proof{Key: c.Grant.Key, Issued: now.Unix()}
	proof.Signature = ed25519.Sign(key, proof.message(device))
	return Ticket{c.Grant, c.Places, device, proof}, nil
}
