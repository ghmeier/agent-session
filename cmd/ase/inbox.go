package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/ghmeier/agent-session/internal/protocol"
)

type received struct {
	protocol.Message
	Address  string            `json:"address"`
	Detail   string            `json:"detail,omitempty"`
	Options  []protocol.Option `json:"options,omitempty"`
	Multiple bool              `json:"multiple,omitempty"`
	FreeText bool              `json:"free_text"`
}

func (ase program) inbox(ctx context.Context, arguments []string) error {
	if len(arguments) > 0 && protocol.IsMailbox(arguments[0]) {
		if _, err := optionsOf("inbox", arguments[1:], "--json"); err != nil {
			return err
		}
		messages, err := ase.node.Inbox(ctx, arguments[0])
		if err != nil {
			return err
		}
		inbox := []received{}
		for _, message := range messages {
			inbox = append(inbox, received{Message: message, Address: protocol.MessageAddress + message.ID, FreeText: true})
		}
		return ase.printInbox(inbox)
	}
	options, err := optionsOf("inbox", arguments, "--json")
	if err != nil {
		return err
	}
	sessions, err := ase.sortedSessions(ctx)
	if err != nil {
		return err
	}
	inbox := []received{}
	for _, session := range sessions {
		for _, question := range session.Questions {
			inbox = append(inbox, received{
				Message: protocol.Message{ID: question.ID, From: protocol.Sender{Session: session.ID, Description: cmp.Or(session.Name, describe(session))}, Text: question.Text, SentAt: question.AskedAt},
				Address: protocol.QuestionAddress + question.ID,
				Detail:  question.Detail, Options: question.Options, Multiple: question.Multiple, FreeText: question.FreeText,
			})
		}
	}
	if options["--json"] {
		return ase.printInbox(inbox)
	}
	if len(inbox) == 0 {
		fmt.Fprintln(ase.output, "No session on this device waits for an answer that you can give here.")
	}
	for _, question := range inbox {
		ase.printQuestion(question)
	}
	return nil
}

func (ase program) printInbox(inbox []received) error {
	return json.NewEncoder(ase.output).Encode(map[string]any{"messages": inbox})
}

func (ase program) printQuestion(question received) {
	fmt.Fprintf(ase.output, "%s, %s:\n  %s\n", printable(question.From.Description, 0), age(time.Since(question.SentAt)), printable(question.Text, 2))
	if question.Detail != "" {
		fmt.Fprintf(ase.output, "\n    %s\n\n", printable(question.Detail, 4))
	}
	for _, option := range question.Options {
		fmt.Fprintf(ase.output, "  - %s\n", printable(option.Label, 4))
		if option.Description != "" {
			fmt.Fprintf(ase.output, "    %s\n", printable(option.Description, 4))
		}
	}
	fmt.Fprintf(ase.output, "Answer with: ase send %s \"<your answer>\"\n\n", question.Address)
}

func printable(text string, indent int) string {
	var shown strings.Builder
	for _, character := range text {
		switch {
		case character == '\n':
			shown.WriteString("\n" + strings.Repeat(" ", indent))
		case character != '\t' && (unicode.IsControl(character) || unicode.Is(unicode.Cf, character)):
			fmt.Fprintf(&shown, "<U+%04X>", character)
		default:
			shown.WriteRune(character)
		}
	}
	return shown.String()
}
