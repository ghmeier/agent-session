package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

var errAnsweredByAgent = errors.New("only the user can answer a prompt, and this runs inside an agent session")

func (ase program) answer(ctx context.Context, arguments []string) error {
	if err := ase.refuseAgents(ctx); err != nil {
		return err
	}
	if len(arguments) == 0 {
		return misused("answer", "answer needs the id of a prompt that ase list shows")
	}
	answer := protocol.PromptAnswer{Prompt: arguments[0], Answers: arguments[1:]}
	if len(answer.Answers) == 0 {
		if file, isFile := ase.input.(*os.File); isFile && isTerminal(file) {
			return misused("answer", "answer needs one answer for each question")
		}
		if err := json.NewDecoder(ase.input).Decode(&answer.Answers); err != nil {
			return fmt.Errorf("reading the answers, a JSON list with one text for each question: %w", err)
		}
	}
	if err := ase.node.AnswerPrompt(ctx, answer); err != nil {
		return err
	}
	fmt.Fprintln(ase.output, "Answered.")
	return nil
}

func (ase program) refuseAgents(ctx context.Context) error {
	for _, variable := range []string{"CLAUDECODE", "CODEX_SESSION_ID", "CODEX_THREAD_ID"} {
		if os.Getenv(variable) != "" {
			return errAnsweredByAgent
		}
	}
	sessions, err := ase.node.Sessions(ctx)
	if err != nil {
		return err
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
