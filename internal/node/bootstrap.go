package node

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ghmeier/agent-session/internal/enrollment"
)

const (
	SetupSecret = "ASE_ENROLL"
	ticketFile  = "cloud.json"
)

func secureRelay(relay string) bool {
	return strings.HasPrefix(relay, "https://") && validateRelay(relay) == nil
}

// Bootstrap runs before the agent, without starting a daemon or contacting a hub.
// ase-link reads a hex-encoded Ed25519 seed from device.key.
func Bootstrap(directory, code string) error {
	if strings.TrimSpace(code) == "" {
		return errors.New("set " + SetupSecret + " in trusted setup before running ase device bootstrap")
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	ticket, err := enrollment.Prepare(code, hex.EncodeToString(public), time.Now())
	if err != nil {
		return err
	}
	if !secureRelay(ticket.Relay) {
		return errors.New("cloud enrollment requires an HTTPS relay")
	}
	data, err := json.Marshal(ticket)
	if err != nil {
		return err
	}
	parent := filepath.Dir(directory)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	// Publish both files together. A failed write must not leave an ordinary
	// device key that the connector could use without a cloud ticket.
	staging, err := os.MkdirTemp(parent, ".ase-bootstrap-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := os.WriteFile(filepath.Join(staging, "device.key"), []byte(hex.EncodeToString(private.Seed())), 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(staging, ticketFile), data, 0600); err != nil {
		return err
	}
	// os.Rename refuses an existing directory. Also reject files and symlinks,
	// including dangling links, without modifying any cached or personal state.
	if _, err := os.Lstat(directory); err == nil {
		return errors.New("cloud enrollment needs a new, uncached state directory for each machine")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(staging, directory)
}

func readTicket(directory string) (*enrollment.Ticket, error) {
	data, err := os.ReadFile(filepath.Join(directory, ticketFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ticket enrollment.Ticket
	if json.Unmarshal(data, &ticket) != nil || !ticket.Grant.Valid() || !secureRelay(ticket.Relay) ||
		!ticket.Grant.Accepts(ticket.Grant.Hubs[0], ticket.Device, ticket.Proof, time.Unix(ticket.Proof.Issued, 0)) {
		return nil, errors.New("invalid cloud enrollment ticket")
	}
	// ase-link generates a new identity if device.key is missing. A ticket
	// must only ever be used with the exact key created during bootstrap.
	key, err := os.ReadFile(filepath.Join(directory, "device.key"))
	if err != nil {
		return nil, err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(key)))
	if err != nil || len(seed) != ed25519.SeedSize ||
		hex.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)) != ticket.Device {
		return nil, errors.New("device.key does not match the cloud enrollment ticket")
	}
	return &ticket, nil
}
