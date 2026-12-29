package codex

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/ghmeier/agent-session/internal/protocol"
)

func SessionIndex() string {
	directory := os.Getenv("CODEX_HOME")
	if directory == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		directory = filepath.Join(home, ".codex")
	}
	return filepath.Join(directory, "session_index.jsonl")
}

func Describe(session protocol.Session) protocol.Session {
	if session.SessionFile == "" {
		return session
	}
	index, err := os.ReadFile(session.SessionFile)
	if err != nil {
		return session
	}
	for line := range bytes.Lines(index) {
		var entry struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.ID == session.ID && entry.Name != "" {
			session.Name = entry.Name
		}
	}
	return session
}
