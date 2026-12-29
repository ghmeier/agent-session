package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"

	"github.com/ghmeier/agent-session/internal/protocol"
)

// Claude Code does not document this file. Its status tells apart what the hooks cannot: a session whose turn ended while
// a subagent or a shell command still runs.
type sessionFile struct {
	SessionID  string `json:"sessionId"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	WaitingFor string `json:"waitingFor"`
}

func SessionFile(processID int) string {
	directory := os.Getenv("CLAUDE_CONFIG_DIR")
	if directory == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		directory = filepath.Join(home, ".claude")
	}
	return filepath.Join(directory, "sessions", strconv.Itoa(processID)+".json")
}

func read(path, sessionID string) (file sessionFile, found bool) {
	content, err := os.ReadFile(path)
	found = err == nil && json.Unmarshal(content, &file) == nil && file.SessionID == sessionID
	return file, found
}

func Waiting(path, sessionID string) (waiting, known bool) {
	file, found := read(path, sessionID)
	return file.Status == "waiting", found
}

func Describe(session protocol.Session) protocol.Session {
	file, found := read(session.SessionFile, session.ID)
	if !found {
		return session
	}
	session.Name = file.Name
	switch file.Status {
	case "idle":
		session.Status = protocol.StatusIdle
	case "busy", "shell":
		session.Status = protocol.StatusBusy
	case "waiting":
		session.Status, session.WaitingFor = protocol.StatusBlocked, file.WaitingFor
	}
	return session
}
