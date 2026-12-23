package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ghmeier/agent-session/internal/checkout"
	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/hook"
	nodeserver "github.com/ghmeier/agent-session/internal/node"
	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

var version string

const usage = `ase, short for agent-session, lets agent sessions on your devices find and message each other.

  ase who                       list the sessions, and the mailboxes that programs read
  ase send <work> [message]     send to the session on a branch, ticket key, pull request, or plan
  ase send @<name> [message]    leave a message in a program's mailbox, such as @opr, or @opr@<device>
  ase reply <message> [text]    answer a message
  ase list                      print the sessions as JSON
  ase inbox @<name>             print a mailbox's messages of the last 7 days as JSON
  ase device                    list the devices paired with this one
  ase device invite             print a code that pairs another device, once, within 10 minutes
  ase device invite --reusable  print a code that pairs any number of devices until it is revoked
  ase device revoke             end that code, and unpair the devices that joined with it
  ase device join <code>        pair with the device that printed the code
  ase device remove <name>      stop trusting a device
  ase device relay <url|off>    set the relay that connects devices on different networks
  ase hook <claude|codex>       handle an agent's hook; the plugin runs this
  ase node                      serve this device's sessions; starts by itself

A message that is not on the command line is read from standard input. A program sends with
--from @<name> before the work, and answers then arrive in its mailbox.`

const (
	hookTimeout = 15 * time.Second
	joinWait    = 5 * time.Second
)

const outsideSender = "outside any agent session: the user, or a program they run such as opr"

func main() {
	code, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "ase:", err)
	}
	os.Exit(code)
}

func run(arguments []string) (int, error) {
	if len(arguments) == 0 || slices.Contains([]string{"help", "--help", "-h"}, arguments[0]) {
		fmt.Println(usage)
		return 0, nil
	}
	if arguments[0] == "--version" {
		fmt.Println(currentVersion())
		return 0, nil
	}
	directory, err := client.StateDirectory()
	if err != nil {
		return 1, err
	}
	ctx, node := context.Background(), client.Local(directory)
	command, rest := arguments[0], arguments[1:]
	switch command {
	case "who":
		err = who(ctx, node)
	case "list":
		err = list(ctx, node)
	case "send":
		err = send(ctx, node, rest)
	case "inbox":
		err = inbox(ctx, node, rest)
	case "reply":
		err = reply(ctx, node, rest)
	case "device":
		err = device(ctx, node, rest)
	case "hook":
		return runHook(ctx, node, rest)
	case "node":
		err = nodeserver.Serve(directory)
	default:
		err = fmt.Errorf("there is no command %q; run ase help", command)
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

func currentVersion() string {
	if version != "" {
		return version
	}
	if build, found := debug.ReadBuildInfo(); found {
		return build.Main.Version
	}
	return "unknown"
}

func runHook(ctx context.Context, node *client.Client, arguments []string) (int, error) {
	if len(arguments) == 0 || !slices.Contains([]string{"claude", "codex"}, arguments[0]) {
		return 1, errors.New("hook needs the agent, claude or codex")
	}
	runner := hook.Runner{Client: node, Agent: arguments[0], Input: os.Stdin, Output: os.Stdout, Errors: os.Stderr}
	if os.Getenv(nodeserver.JoinVariable) != "" {
		runner.JoinWait = joinWait
	}
	if slices.Contains(arguments, "--wait") {
		return runner.Wait(untilParentEnds(ctx))
	}
	ctx, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()
	if err := runner.Run(ctx); err != nil {
		return 1, err
	}
	return 0, nil
}

func untilParentEnds(ctx context.Context) context.Context {
	ctx, cancel := context.WithCancel(ctx)
	parent := os.Getppid()
	go func() {
		for os.Getppid() == parent {
			time.Sleep(time.Second)
		}
		cancel()
	}()
	return ctx
}

func sortedSessions(ctx context.Context, node *client.Client) ([]protocol.Session, error) {
	sessions, err := node.Sessions(ctx)
	slices.SortFunc(sessions, func(first, second protocol.Session) int { return second.LastActive.Compare(first.LastActive) })
	return sessions, err
}

func who(ctx context.Context, node *client.Client) error {
	sessions, err := sortedSessions(ctx, node)
	if err != nil {
		return err
	}
	mailboxes, err := node.Mailboxes(ctx)
	if err != nil {
		return err
	}
	if len(mailboxes) > 0 {
		defer fmt.Printf("\nMailboxes that a program is reading: %s\n", strings.Join(mailboxes, ", "))
	}
	if len(sessions) == 0 {
		fmt.Println("No agent sessions are running with the agent-session plugin.")
		return nil
	}
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "STATUS\tAGENT\tDEVICE\tREPOSITORY\tBRANCH\tACTIVE\tSESSION")
	for _, session := range sessions {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s ago\t%s\n", session.Status, session.Agent, session.Device, cmp.Or(session.Repository, session.Directory),
			cmp.Or(session.Branch, "-"), time.Since(session.LastActive).Round(time.Second), session.ID)
	}
	return table.Flush()
}

func list(ctx context.Context, node *client.Client) error {
	sessions, err := sortedSessions(ctx, node)
	if err != nil {
		return err
	}
	type listed struct {
		ID         string          `json:"id"`
		Name       string          `json:"name"`
		Repository string          `json:"repository,omitempty"`
		Branch     string          `json:"branch,omitempty"`
		Status     protocol.Status `json:"status"`
		LastActive time.Time       `json:"last_active"`
		LastReply  *protocol.Reply `json:"last_reply,omitempty"`
		protocol.Mentions
	}
	output := struct {
		Sessions []listed `json:"sessions"`
	}{Sessions: []listed{}}
	here, _ := os.Hostname()
	for _, session := range sessions {
		name := describe(session)
		if session.Device != here {
			name += ", " + session.Device
		}
		output.Sessions = append(output.Sessions, listed{
			ID: session.ID, Name: name, Repository: session.Repository, Branch: session.Branch,
			Status: session.Status, LastActive: session.LastActive, LastReply: session.LastReply, Mentions: session.Mentions,
		})
	}
	return json.NewEncoder(os.Stdout).Encode(output)
}

var sessionID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func inbox(ctx context.Context, node *client.Client, arguments []string) error {
	if len(arguments) != 1 || !protocol.IsMailbox(arguments[0]) {
		return errors.New("inbox needs one mailbox, such as @opr")
	}
	messages, err := node.Inbox(ctx, arguments[0])
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"messages": messages})
}

func send(ctx context.Context, node *client.Client, arguments []string) error {
	mailbox := ""
	if len(arguments) > 0 && arguments[0] == "--from" {
		if len(arguments) < 2 || !protocol.IsMailbox(arguments[1]) {
			return errors.New("--from needs a mailbox, such as @opr")
		}
		mailbox, arguments = arguments[1], arguments[2:]
	}
	if len(arguments) == 0 {
		return errors.New("send needs the work or the session to send to")
	}
	target := arguments[0]
	text, err := messageText(arguments[1:])
	if err != nil {
		return err
	}
	sessions, err := node.Sessions(ctx)
	if err != nil {
		return err
	}
	if sessionID.MatchString(target) && !slices.ContainsFunc(sessions, func(session protocol.Session) bool { return session.ID == target }) {
		return fmt.Errorf("no running session has the id %s", target)
	}
	directory, err := os.Getwd()
	if err != nil {
		return err
	}
	from := sender(sessions)
	if mailbox != "" {
		from = protocol.Sender{Mailbox: mailbox, Description: mailbox + ", a program the user runs"}
	}
	result, err := node.Send(ctx, protocol.Message{
		Target: target, Repository: checkout.At(directory).Repository, From: from, Text: text,
	})
	if err != nil {
		return err
	}
	if protocol.IsMailbox(target) {
		fmt.Printf("Left in the mailbox %s.\n", target)
		return nil
	}
	if result.Recipient == nil {
		fmt.Printf("No session is on %s. The next one on it gets the message, within 7 days.\n", target)
		return nil
	}
	fmt.Printf("Sent to %s, which is %s.\n", describe(*result.Recipient), result.Recipient.Status)
	return nil
}

func reply(ctx context.Context, node *client.Client, arguments []string) error {
	if len(arguments) == 0 {
		return errors.New("reply needs the id of the message it answers")
	}
	text, err := messageText(arguments[1:])
	if err != nil {
		return err
	}
	sessions, err := node.Sessions(ctx)
	if err != nil {
		return err
	}
	if err := node.Reply(ctx, protocol.ReplyRequest{Message: arguments[0], From: sender(sessions), Text: text}); err != nil {
		return err
	}
	fmt.Println("Answered.")
	return nil
}

func device(ctx context.Context, node *client.Client, arguments []string) error {
	switch {
	case len(arguments) == 0:
		return listDevices(ctx, node)
	case slices.Equal(arguments, []string{"invite", "--reusable"}):
		invitation, err := node.Invite(ctx, protocol.InviteRequest{Reusable: true})
		if err != nil {
			return err
		}
		fmt.Printf("%s\n\nAnyone with this code can pair until you run ase device revoke, so keep it like a password.\n"+
			"A machine with it in the variable %s joins by itself. This device forgets it after 7 days without contact.\n", invitation.Code, nodeserver.JoinVariable)
		return nil
	case len(arguments) == 1 && arguments[0] == "revoke":
		if err := node.Revoke(ctx); err != nil {
			return err
		}
		fmt.Println("The reusable code no longer works, and the devices that joined with it are unpaired.")
		return nil
	case len(arguments) == 1 && arguments[0] == "invite":
		invitation, err := node.Invite(ctx, protocol.InviteRequest{})
		if err != nil {
			return err
		}
		fmt.Printf("On the other device, within 10 minutes, run:\n\n  ase device join %s\n\nIt can then see and message the sessions here, and the other way around.\n", invitation.Code)
		return nil
	case len(arguments) == 2 && arguments[0] == "join":
		joined, err := node.Join(ctx, arguments[1])
		if err != nil {
			return err
		}
		fmt.Printf("Paired with %s.\n", joined.Name)
		return nil
	case len(arguments) == 2 && arguments[0] == "remove":
		if err := node.RemoveDevice(ctx, arguments[1]); err != nil {
			return err
		}
		fmt.Printf("Removed %s.\n", arguments[1])
		return nil
	case len(arguments) == 2 && arguments[0] == "relay":
		relay := arguments[1]
		if relay == "off" {
			relay = ""
		}
		return node.SetRelay(ctx, relay)
	}
	return errors.New("device takes invite, invite --reusable, revoke, join <code>, remove <name>, or relay <url|off>")
}

func listDevices(ctx context.Context, node *client.Client) error {
	list, err := node.Devices(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("This device is %s. Relay: %s.\n", list.Name, cmp.Or(withoutToken(list.Relay), "none, so devices connect on the same network only"))
	for _, paired := range list.Devices {
		state := "not reachable now; messages wait for it"
		if paired.Reachable {
			state = "connected"
		}
		if paired.Temporary {
			state += "; joined with the reusable code"
		}
		fmt.Printf("  %s: %s\n", paired.Name, state)
	}
	return nil
}

func withoutToken(relay string) string {
	address, err := url.Parse(relay)
	if err != nil {
		return ""
	}
	address.User = nil
	return address.String()
}

func sender(sessions []protocol.Session) protocol.Sender {
	table, err := process.Running()
	if err != nil {
		return protocol.Sender{Description: "an unknown sender"}
	}
	for _, ancestor := range table.Ancestors(os.Getpid()) {
		for _, session := range sessions {
			if session.ProcessID == ancestor.ID {
				return protocol.Sender{Session: session.ID, Description: "another agent session, " + describe(session)}
			}
		}
	}
	return protocol.Sender{Description: outsideSender}
}

func describe(session protocol.Session) string {
	place := cmp.Or(session.Repository, session.Directory)
	if session.Branch != "" {
		place += " on " + session.Branch
	}
	return fmt.Sprintf("%s in %s", session.Agent, place)
}

func messageText(arguments []string) (string, error) {
	text := strings.Join(arguments, " ")
	if len(arguments) == 0 {
		content, err := io.ReadAll(os.Stdin)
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
