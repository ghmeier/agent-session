package codex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ghmeier/agent-session/internal/protocol"
)

func TestASessionHasTheLastNameThatCodexGaveIt(t *testing.T) {
	const id, renamed = "one", "Fix the date format"
	index := filepath.Join(t.TempDir(), "session_index.jsonl")
	lines := `{"id":"one","thread_name":"New session"}` + "\n" + `{"id":"one","thread_name":"` + renamed + `"}` + "\n" + `{"id":"two","thread_name":"Other"}` + "\n"
	if err := os.WriteFile(index, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	described := Describe(protocol.Session{ID: id, SessionFile: index})

	if described.Name != renamed {
		t.Fatalf("name = %q", described.Name)
	}
}
