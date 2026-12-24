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
	if err := os.MkdirAll(filepath.Dir(directory), 0700); err != nil {
		return err
	}
	// Never certify a cached or agent-supplied key or overwrite personal state.
	if err := os.Mkdir(directory, 0700); err != nil {
		return errors.New("cloud enrollment needs a new, uncached state directory for each machine")
	}
	if err := os.WriteFile(filepath.Join(directory, "device.key"), []byte(hex.EncodeToString(private.Seed())), 0600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, ticketFile), data, 0600)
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
	return &ticket, nil
}
