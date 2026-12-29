package node

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/protocol"
)

func TestAPairedDeviceDoesNotGetTheQuestionsOfASession(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	file := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(file, []byte(`{"sessionId":"worker","status":"waiting"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := laptop.Register(t.Context(), protocol.Session{ID: "worker", SessionFile: file}); err != nil {
		t.Fatal(err)
	}
	go laptop.Ask(t.Context(), protocol.AskRequest{Session: "worker", Questions: []protocol.Question{{Text: "Allow Bash?"}}})
	for deadline := time.Now().Add(10 * time.Second); len(only(t, laptop).Questions) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the question is not open")
		}
	}

	status, err := laptopNode.greeted(idOf("desktop"), protocol.Greeting{})

	if err != nil || len(status.Sessions) != 1 || len(status.Sessions[0].Questions) > 0 {
		t.Errorf("the paired device gets %+v, %v", status.Sessions, err)
	}
}

func only(t *testing.T, device *client.Client) protocol.Session {
	t.Helper()
	sessions, err := device.Sessions(t.Context())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	return sessions[0]
}
