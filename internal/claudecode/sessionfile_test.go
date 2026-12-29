package claudecode

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ghmeier/agent-session/internal/protocol"
)

func TestDescribeTakesTheNameAndStatusFromTheSessionFile(t *testing.T) {
	const id, name = "one", "Fix the date format"
	tests := []struct {
		label, content string
		expected       protocol.Session
	}{
		{"a subagent still runs", `{"sessionId":"one","name":"Fix the date format","status":"busy"}`, protocol.Session{Name: name, Status: protocol.StatusBusy}},
		{"a shell command still runs", `{"sessionId":"one","name":"Fix the date format","status":"shell"}`, protocol.Session{Name: name, Status: protocol.StatusBusy}},
		{"a prompt is open", `{"sessionId":"one","name":"Fix the date format","status":"waiting","waitingFor":"permission prompt"}`, protocol.Session{Name: name, Status: protocol.StatusBlocked, WaitingFor: "permission prompt"}},
		{"an unknown status", `{"sessionId":"one","name":"Fix the date format","status":"new"}`, protocol.Session{Name: name, Status: protocol.StatusIdle}},
		{"another session in the same process", `{"sessionId":"two","name":"Other","status":"busy"}`, protocol.Session{Status: protocol.StatusIdle}},
		{"an unreadable file", `{`, protocol.Session{Status: protocol.StatusIdle}},
	}
	for _, test := range tests {
		t.Run(test.label, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "7.json")
			if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
				t.Fatal(err)
			}

			described := Describe(protocol.Session{ID: id, Status: protocol.StatusIdle, SessionFile: path})

			if described.Name != test.expected.Name || described.Status != test.expected.Status || described.WaitingFor != test.expected.WaitingFor {
				t.Fatalf("described = %+v", described)
			}
		})
	}
}
