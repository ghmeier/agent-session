package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ghmeier/agent-session/internal/checkout"
	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

const (
	outsideSender = "outside any agent session: the user, or a program they run such as opr"

	shortIDLength      = 8
	suggestedWorkLimit = 5
)

var (
	sessionID       = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	sessionIDPrefix = regexp.MustCompile(`^[0-9a-f]{8}[0-9a-f-]*$`)
)

func (ase program) sortedSessions(ctx context.Context) ([]protocol.Session, error) {
	sessions, err := ase.node.Sessions(ctx)
	slices.SortFunc(sessions, func(first, second protocol.Session) int { return second.LastActive.Compare(first.LastActive) })
	return sessions, err
}

func (ase program) who(ctx context.Context, arguments []string) error {
	if err := withoutArguments("who", arguments); err != nil {
		return err
	}
	sessions, err := ase.sortedSessions(ctx)
	if err != nil {
		return err
	}
	mailboxes, err := ase.node.Mailboxes(ctx)
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		fmt.Fprintln(ase.output, "No sessions are running with the plugin. ase setup --check shows whether it is installed;\na session that was open before that has to be restarted.")
	} else {
		current, _, _ := currentSession(sessions)
		if err := printSessions(ase.output, sessions, current.ID); err != nil {
			return err
		}
	}
	if len(mailboxes) > 0 {
		fmt.Fprintf(ase.output, "\nMailboxes that programs read: %s\n", strings.Join(mailboxes, ", "))
	}
	return nil
}

type column struct {
	title string
	value func(session protocol.Session) string
}

func printSessions(output io.Writer, sessions []protocol.Session, current string) error {
	idLength := uniqueIDLength(sessions)
	columns := []column{
		{"SESSION", func(session protocol.Session) string { return session.ID[:min(idLength, len(session.ID))] }},
		{"STATUS", func(session protocol.Session) string { return string(session.Status) }},
		{"ACTIVE", func(session protocol.Session) string { return age(time.Since(session.LastActive)) }},
		{"AGENT", func(session protocol.Session) string { return session.Agent }},
		{"REPOSITORY", func(session protocol.Session) string { return cmp.Or(session.Repository, session.Directory) }},
		{"BRANCH", func(session protocol.Session) string { return session.Branch }},
		{"WORK", func(session protocol.Session) string { return latestWork(session) }},
	}
	if slices.ContainsFunc(sessions, func(session protocol.Session) bool { return session.DeviceID != "" }) {
		columns = append(columns, column{"DEVICE", deviceOf})
	}
	columns = slices.DeleteFunc(columns, func(column column) bool {
		return !slices.ContainsFunc(sessions, func(session protocol.Session) bool { return column.value(session) != "" })
	})
	table := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	var titles []string
	for _, column := range columns {
		titles = append(titles, column.title)
	}
	fmt.Fprintln(table, strings.Join(titles, "\t"))
	for _, session := range sessions {
		var values []string
		for _, column := range columns {
			values = append(values, cmp.Or(column.value(session), "-"))
		}
		if session.ID == current {
			values[len(values)-1] += "  (this session)"
		}
		fmt.Fprintln(table, strings.Join(values, "\t"))
	}
	return table.Flush()
}

func deviceOf(session protocol.Session) string {
	device := strings.TrimSuffix(session.Device, ".local")
	if session.Through != "" {
		device += " through " + strings.TrimSuffix(session.Through, ".local")
	}
	return device
}

func uniqueIDLength(sessions []protocol.Session) int {
	for length := shortIDLength; ; length++ {
		seen, longest := map[string]bool{}, 0
		for _, session := range sessions {
			seen[session.ID[:min(length, len(session.ID))]] = true
			longest = max(longest, len(session.ID))
		}
		if len(seen) == len(sessions) || length >= longest {
			return length
		}
	}
}

func age(elapsed time.Duration) string {
	switch {
	case elapsed < time.Minute:
		return "now"
	case elapsed < time.Hour:
		return fmt.Sprintf("%dm ago", int(elapsed.Minutes()))
	case elapsed < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(elapsed.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(elapsed.Hours()/24))
}

func latestWork(session protocol.Session) string {
	var work []string
	if len(session.Claims) > 0 && session.Claims[0].Branch != session.Branch {
		work = append(work, session.Claims[0].Branch)
	}
	mentions := session.Mentions
	if len(mentions.PullRequests) > 0 {
		work = append(work, fmt.Sprintf("%s#%d", mentions.PullRequests[0].Repository, mentions.PullRequests[0].Number))
	}
	if len(mentions.Documents) > 0 {
		work = append(work, mentions.Documents[0].File)
	}
	return strings.Join(work, ", ")
}

func (ase program) list(ctx context.Context, arguments []string) error {
	if err := withoutArguments("list", arguments); err != nil {
		return err
	}
	sessions, err := ase.sortedSessions(ctx)
	if err != nil {
		return err
	}
	type listed struct {
		ID         string                 `json:"id"`
		Name       string                 `json:"name"`
		Agent      string                 `json:"agent"`
		Directory  string                 `json:"directory,omitempty"`
		Repository string                 `json:"repository,omitempty"`
		Branch     string                 `json:"branch,omitempty"`
		Status     protocol.Status        `json:"status"`
		WaitingFor string                 `json:"waiting_for,omitempty"`
		Questions  []protocol.Question    `json:"questions,omitempty"`
		LastActive time.Time              `json:"last_active"`
		LastReply  *protocol.Reply        `json:"last_reply,omitempty"`
		UsageLimit *protocol.UsageLimit   `json:"usage_limit,omitempty"`
		Claims     []protocol.Claim       `json:"claimed_branches,omitempty"`
		WorksOn    []protocol.PullRequest `json:"works_on,omitempty"`
		protocol.Mentions
	}
	output := struct {
		Sessions []listed `json:"sessions"`
	}{Sessions: []listed{}}
	for _, session := range sessions {
		name := cmp.Or(session.Name, describe(session))
		if session.DeviceID != "" {
			name += ", " + session.Device
		}
		output.Sessions = append(output.Sessions, listed{
			ID: session.ID, Name: name, Agent: session.Agent, Directory: session.Directory, Repository: session.Repository, Branch: session.Branch,
			Status: session.Status, WaitingFor: session.WaitingFor, Questions: session.Questions, LastActive: session.LastActive, LastReply: session.LastReply, UsageLimit: session.UsageLimit, Claims: session.Claims, WorksOn: session.WorksOn, Mentions: session.Mentions,
		})
	}
	return json.NewEncoder(ase.output).Encode(output)
}

func (ase program) inbox(ctx context.Context, arguments []string) error {
	if len(arguments) != 1 || !protocol.IsMailbox(arguments[0]) {
		return misused("inbox", "inbox needs one mailbox, such as @opr")
	}
	messages, err := ase.node.Inbox(ctx, arguments[0])
	if err != nil {
		return err
	}
	return json.NewEncoder(ase.output).Encode(map[string]any{"messages": messages})
}

func (ase program) send(ctx context.Context, arguments []string) error {
	mailbox := ""
	if len(arguments) > 0 && arguments[0] == "--from" {
		if len(arguments) < 2 || !protocol.IsMailbox(arguments[1]) {
			return misused("send", "--from needs a mailbox, such as @opr")
		}
		mailbox, arguments = arguments[1], arguments[2:]
	}
	if len(arguments) == 0 {
		return misused("send", "send needs the work or the session to send to")
	}
	if strings.HasPrefix(arguments[0], "-") {
		return misused("send", fmt.Sprintf("send has no option %q", arguments[0]))
	}
	text, err := ase.messageText(arguments[1:])
	if err != nil {
		return err
	}
	sessions, err := ase.sortedSessions(ctx)
	if err != nil {
		return err
	}
	target, err := fullSessionID(arguments[0], sessions)
	if err != nil {
		return err
	}
	directory, err := os.Getwd()
	if err != nil {
		return err
	}
	from := sender(sessions)
	if mailbox != "" {
		from = protocol.Sender{Mailbox: mailbox, Description: mailbox + ", a program the user runs"}
	}
	result, err := ase.node.Send(ctx, protocol.Message{
		Target: target, Repository: checkout.At(directory).Repository, From: from, Text: text,
	})
	if err != nil {
		return err
	}
	if protocol.IsMailbox(target) {
		fmt.Fprintf(ase.output, "Left in the mailbox %s.\n", target)
		return nil
	}
	if result.Recipient == nil {
		fmt.Fprintf(ase.output, "No session is on %s yet. The message waits up to 7 days for one.\n", target)
		if work := workToSuggest(sessions, from.Session); len(work) > 0 {
			fmt.Fprintf(ase.output, "Sessions are on: %s\n", strings.Join(work, ", "))
		}
		return nil
	}
	fmt.Fprintf(ase.output, "Sent to %s. %s\n", describe(*result.Recipient), whenRead(*result.Recipient))
	return nil
}

func fullSessionID(target string, sessions []protocol.Session) (string, error) {
	if !sessionIDPrefix.MatchString(target) {
		return target, nil
	}
	var matching []string
	for _, session := range sessions {
		if strings.HasPrefix(session.ID, target) {
			matching = append(matching, session.ID)
		}
	}
	switch {
	case len(matching) == 1:
		return matching[0], nil
	case len(matching) > 1:
		return "", fmt.Errorf("several sessions have an id that starts with %s: %s", target, strings.Join(matching, ", "))
	case sessionID.MatchString(target):
		return "", fmt.Errorf("no running session has the id %s", target)
	}
	return target, nil
}

func workToSuggest(sessions []protocol.Session, own string) []string {
	var work []string
	for _, session := range sessions {
		if session.ID != own && session.Branch != "" && !slices.Contains(work, session.Branch) && len(work) < suggestedWorkLimit {
			work = append(work, session.Branch)
		}
	}
	return work
}

func whenRead(recipient protocol.Session) string {
	switch {
	case recipient.Status == protocol.StatusBusy:
		return "It is busy, and reads the message after its current step."
	case recipient.Status == protocol.StatusBlocked:
		return "It is waiting for the user's answer, and reads the message after that."
	case recipient.Agent == "codex":
		return "It is idle, and reads the message with the user's next prompt."
	}
	return "It is idle, and wakes up to read the message."
}

func (ase program) reply(ctx context.Context, arguments []string) error {
	if len(arguments) == 0 {
		return misused("reply", "reply needs the id of the message or the question it answers")
	}
	if strings.HasPrefix(arguments[0], "-") {
		return misused("reply", fmt.Sprintf("reply has no option %q", arguments[0]))
	}
	text, err := ase.messageText(arguments[1:])
	if err != nil {
		return err
	}
	sessions, err := ase.node.Sessions(ctx)
	if err != nil {
		return err
	}
	if asksQuestion(sessions, arguments[0]) {
		if err = refuseAgents(sessions); err == nil {
			err = ase.node.Answer(ctx, protocol.AnswerRequest{Question: arguments[0], Text: text})
		}
	} else {
		err = ase.node.Reply(ctx, protocol.ReplyRequest{Message: arguments[0], From: sender(sessions), Text: text})
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(ase.output, "Answered.")
	return nil
}

func currentSession(sessions []protocol.Session) (current protocol.Session, found bool, err error) {
	table, err := process.Running()
	if err != nil {
		return protocol.Session{}, false, err
	}
	for _, ancestor := range table.Ancestors(os.Getpid()) {
		inProcess := slices.DeleteFunc(slices.Clone(sessions), func(session protocol.Session) bool { return session.ProcessID != ancestor.ID })
		if len(inProcess) == 0 {
			continue
		}
		// Codex runs the sessions of several terminals in one process.
		named := slices.IndexFunc(inProcess, func(session protocol.Session) bool { return session.ID == os.Getenv("CODEX_SESSION_ID") })
		return inProcess[max(named, 0)], true, nil
	}
	return protocol.Session{}, false, nil
}

func sender(sessions []protocol.Session) protocol.Sender {
	session, found, err := currentSession(sessions)
	switch {
	case err != nil:
		return protocol.Sender{Description: "an unknown sender"}
	case !found:
		return protocol.Sender{Description: outsideSender}
	}
	return protocol.Sender{Session: session.ID, Description: "another agent session, " + describe(session)}
}

func describe(session protocol.Session) string {
	place := cmp.Or(session.Repository, session.Directory)
	if session.Branch != "" {
		place += " on " + session.Branch
	}
	return fmt.Sprintf("%s in %s", session.Agent, place)
}

func (ase program) messageText(arguments []string) (string, error) {
	text := strings.Join(arguments, " ")
	if len(arguments) == 0 {
		if file, isFile := ase.input.(*os.File); isFile && isTerminal(file) {
			fmt.Fprintln(os.Stderr, "Type the message, then press Enter and Ctrl-D.")
		}
		content, err := io.ReadAll(ase.input)
		if err != nil {
			return "", err
		}
		text = string(content)
	}
	if text = strings.TrimSpace(text); text == "" {
		return "", errors.New("the message is empty")
	}
	return text, nil
}
