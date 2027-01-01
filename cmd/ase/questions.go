package main

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

var errAnsweredByAgent = errors.New("only the user can answer this, and this runs inside an agent session")

func refuseAgents(sessions []protocol.Session) error {
	for _, variable := range []string{"CLAUDECODE", "CODEX_SESSION_ID", "CODEX_THREAD_ID"} {
		if os.Getenv(variable) != "" {
			return errAnsweredByAgent
		}
	}
	table, err := process.Running()
	if err != nil {
		return fmt.Errorf("finding out who answers: %w", err)
	}
	for _, ancestor := range table.Ancestors(os.Getpid()) {
		isSession := slices.ContainsFunc(sessions, func(session protocol.Session) bool { return session.ProcessID == ancestor.ID })
		if isSession || slices.Contains([]string{"claude", "codex", "pi", "agy"}, ancestor.Name) {
			return errAnsweredByAgent
		}
	}
	return nil
}
