package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ghmeier/agent-session/internal/enrollment"
)

func bootstrapCode(t *testing.T, relay string) string {
	t.Helper()
	_, code, err := enrollment.Issue("codex", relay, []string{idOf("hub")})
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestBootstrapRejectsInvalidSetupWithoutCreatingState(t *testing.T) {
	for _, code := range []string{"", "invalid-secret", bootstrapCode(t, "http://token@relay.example.com")} {
		dir := filepath.Join(t.TempDir(), "state")
		err := Bootstrap(dir, code)
		if err == nil || code != "" && strings.Contains(err.Error(), code) || strings.Contains(err.Error(), "token") {
			t.Fatal("invalid credential accepted or disclosed")
		}
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatalf("unexpected state after invalid credential: %v", err)
		}
	}
}

func TestBootstrapPreservesExistingState(t *testing.T) {
	code := bootstrapCode(t, "https://relay.example.com")
	parent := t.TempDir()
	dir := filepath.Join(parent, "existing")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, link} {
		if err := Bootstrap(path, code); err == nil {
			t.Fatal("accepted an existing directory or symlink")
		}
	}
	key := filepath.Join(dir, "device.key")
	if err := os.WriteFile(key, []byte("personal key"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Bootstrap(dir, code); err == nil {
		t.Fatal("accepted cached device key")
	}
	if data, err := os.ReadFile(key); err != nil || string(data) != "personal key" {
		t.Fatal("changed existing key", err)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 2 {
		t.Fatal("left staging files", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("changed cached state", err)
	}
}

func TestCloudTicketNeedsOriginalDeviceKey(t *testing.T) {
	code := bootstrapCode(t, "https://relay.example.com")
	dir := filepath.Join(t.TempDir(), "state")
	if err := Bootstrap(dir, code); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "device.key")
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, err := New("cloud", dir); err == nil {
		t.Fatal("loaded cloud ticket without device key")
	}
	for _, value := range []string{"invalid", strings.Repeat("a", 64)} {
		if err := os.WriteFile(key, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := New("cloud", dir); err == nil || strings.Contains(err.Error(), value) {
			t.Fatal("incorrect device key accepted or disclosed")
		}
	}
}
