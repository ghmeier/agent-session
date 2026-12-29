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

func asksQuestion(sessions []protocol.Session, id string) bool {
	return slices.ContainsFunc(sessions, func(session protocol.Session) bool {
		return slices.ContainsFunc(session.Questions, func(question protocol.Question) bool { return question.ID == id })
	})
}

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
		if isSession || ancestor.Name == "claude" || ancestor.Name == "codex" {
			return errAnsweredByAgent
		}
	}
	return nil
}
