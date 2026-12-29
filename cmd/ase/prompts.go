package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

var errAnsweredByAgent = errors.New("only the user can answer a prompt, and this runs inside an agent session")

func (ase program) prompts(ctx context.Context, arguments []string) error {
	if err := withoutArguments("prompts", arguments); err != nil {
		return err
	}
	prompts, err := ase.node.Prompts(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(ase.output).Encode(map[string]any{"prompts": prompts})
}

func (ase program) answer(ctx context.Context, arguments []string) error {
	if err := ase.refuseAgents(ctx); err != nil {
		return err
	}
	answer, err := answerFrom(arguments, ase.input)
	if err != nil {
		return err
	}
	if err := ase.node.AnswerPrompt(ctx, answer); err != nil {
		return err
	}
	fmt.Fprintln(ase.output, "Answered.")
	return nil
}

func answerFrom(arguments []string, input io.Reader) (protocol.PromptAnswer, error) {
	if len(arguments) < 2 {
		return protocol.PromptAnswer{}, misused("answer", "answer needs the prompt's id and --allow, --deny or --answers")
	}
	answer := protocol.PromptAnswer{Prompt: arguments[0]}
	choice, rest := arguments[1], arguments[2:]
	switch {
	case choice == "--deny":
		answer.Reason = strings.Join(rest, " ")
	case len(rest) > 0:
		return protocol.PromptAnswer{}, misused("answer", fmt.Sprintf("%s takes nothing after it", choice))
	case choice == "--allow":
		answer.Allow = true
	case choice == "--answers":
		answer.Allow = true
		if err := json.NewDecoder(input).Decode(&answer.Answers); err != nil {
			return protocol.PromptAnswer{}, fmt.Errorf("reading the answers, a JSON object with each question and its answer: %w", err)
		}
	default:
		return protocol.PromptAnswer{}, misused("answer", fmt.Sprintf("answer does not take %q", choice))
	}
	return answer, nil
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
