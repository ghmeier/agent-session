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
	keyFile     = "device.key"
	ticketFile  = "cloud.json"
)

func secureRelay(relay string) bool {
	return strings.HasPrefix(relay, "https://") && validateRelay(relay) == nil
}

func canFindHubs(ticket enrollment.Ticket) bool {
	if ticket.Relay == "" {
		return len(ticket.Addresses) > 0
	}
	return secureRelay(ticket.Relay)
}

// Bootstrap runs before the agent, without starting a daemon or contacting a hub.
// ase-link reads a hex-encoded Ed25519 seed from device.key.
func Bootstrap(directory, code string) error {
	if strings.TrimSpace(code) == "" {
		return errors.New("set " + SetupSecret + " in trusted setup before running ase device bootstrap")
	}
	key, ticket, err := newIdentity(code)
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
	if err := os.WriteFile(filepath.Join(staging, keyFile), key, 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(staging, ticketFile), ticket, 0600); err != nil {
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

func newIdentity(code string) (key, ticket []byte, err error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	prepared, err := enrollment.Prepare(code, hex.EncodeToString(public), time.Now())
	if err != nil {
		return nil, nil, err
	}
	if !canFindHubs(prepared) {
		return nil, nil, errors.New("this code has neither an HTTPS relay nor an address of a hub; make a new one with ase device invite --reusable --name <env>")
	}
	ticket, err = json.Marshal(prepared)
	return []byte(hex.EncodeToString(private.Seed())), ticket, err
}

// enrollAtStart serves machines without a trusted setup step, where the agent
// can read the credential. The node calls it while holding the directory's lock.
// An existing ticket is kept even after its deadline, so restarts never renew it.
func enrollAtStart(directory, code string) error {
	if _, err := os.Lstat(filepath.Join(directory, ticketFile)); err == nil {
		return nil
	}
	for _, name := range []string{keyFile, "state.json"} {
		if _, err := os.Lstat(filepath.Join(directory, name)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("this machine already has a device identity or state, so it was not enrolled; start a fresh one")
		}
	}
	key, ticket, err := newIdentity(code)
	if err != nil {
		return err
	}
	// Write the ticket first. Without its key, the node refuses to start
	// instead of continuing under an identity that never enrolled.
	path := filepath.Join(directory, ticketFile)
	if err = os.WriteFile(path, ticket, 0600); err == nil {
		err = os.WriteFile(filepath.Join(directory, keyFile), key, 0600)
	}
	if err != nil {
		os.Remove(filepath.Join(directory, keyFile))
		os.Remove(path)
	}
	return err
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
	if json.Unmarshal(data, &ticket) != nil || !ticket.Grant.Valid() || !canFindHubs(ticket) ||
		!ticket.Grant.Accepts(ticket.Grant.Hubs[0], ticket.Device, ticket.Proof, time.Unix(ticket.Proof.Issued, 0)) {
		return nil, errors.New("invalid cloud enrollment ticket")
	}
	// ase-link generates a new identity if device.key is missing. A ticket
	// must only ever be used with the exact key created during bootstrap.
	key, err := os.ReadFile(filepath.Join(directory, keyFile))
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
