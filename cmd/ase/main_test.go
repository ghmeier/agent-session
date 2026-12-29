package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/node"
	"github.com/ghmeier/agent-session/internal/protocol"
)

const (
	firstID  = "6a81c76c-c92d-5de5-9b58-8770ae60044d"
	secondID = "6a81c76c-d1aa-7780-8cba-b6562fd7d48b"
	otherID  = "7f486fe9-8644-4605-ad4f-f3f05e066dfc"
)

func newProgram(t *testing.T, sessions ...protocol.Session) (program, *bytes.Buffer) {
	t.Helper()
	served, err := node.New("laptop", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(served.LocalHandler())
	t.Cleanup(server.Close)
	connected := client.New(func(context.Context) (net.Conn, error) { return net.Dial("tcp", server.Listener.Addr().String()) })
	for _, session := range sessions {
		if err := connected.Register(t.Context(), session); err != nil {
			t.Fatal(err)
		}
	}
	output := &bytes.Buffer{}
	return program{node: connected, input: strings.NewReader(""), output: output}, output
}

func TestEveryCommandHasHelp(t *testing.T) {
	for _, command := range []string{"setup", "who", "send", "reply", "device", "list", "inbox", "hook", "node"} {
		text, err := helpFor(command)

		if err != nil || !strings.HasPrefix(text, "Usage: ase "+command) {
			t.Errorf("the help of %s is %q, %v", command, text, err)
		}
	}
}

func TestHelpOptionIsNotSentAsAMessage(t *testing.T) {
	if !asksForHelp([]string{"--help"}) || !asksForHelp([]string{"invite", "-h"}) {
		t.Error("a help option does not ask for help")
	}
	if asksForHelp([]string{"issue-12", "Does", "it", "take", "--help"}) {
		t.Error("a message that ends in --help asks for help")
	}
}

func TestAnAgentSessionCannotAnswerAQuestion(t *testing.T) {
	for name, test := range map[string]struct {
		variable  string
		processID int
	}{
		"known by its environment": {"1", 0},
		"known by its process":     {"", os.Getppid()},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "session.json")
			if err := os.WriteFile(file, []byte(`{"sessionId":"`+firstID+`","status":"waiting"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			ase, _ := newProgram(t, protocol.Session{ID: firstID, SessionFile: file, ProcessID: test.processID})
			for _, variable := range []string{"CODEX_SESSION_ID", "CODEX_THREAD_ID"} {
				t.Setenv(variable, "")
			}
			t.Setenv("CLAUDECODE", test.variable)
			consent := protocol.Option{Label: "Allow once"}
			go ase.node.Ask(t.Context(), protocol.AskRequest{Session: firstID, Questions: []protocol.Question{{Options: []protocol.Option{consent}}}})

			err := ase.send(t.Context(), []string{protocol.QuestionAddress + openQuestion(t, ase).ID, consent.Label})

			if !errors.Is(err, errAnsweredByAgent) {
				t.Errorf("send returned %v", err)
			}
		})
	}
}

func TestInboxShowsAQuestionWithCharactersThatWouldHideTextInIt(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(file, []byte(`{"sessionId":"`+firstID+`","status":"waiting"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ase, output := newProgram(t, protocol.Session{ID: firstID, SessionFile: file})
	go ase.node.Ask(t.Context(), protocol.AskRequest{Session: firstID, Questions: []protocol.Question{{Text: "Allow Bash?", Detail: "rm -r build\x1b[2K\rls"}}})
	question := openQuestion(t, ase)

	err := ase.inbox(t.Context(), nil)

	if shown := output.String(); err != nil || !strings.Contains(shown, "rm -r build<U+001B>[2K<U+000D>ls") || !strings.Contains(shown, "ase send "+protocol.QuestionAddress+question.ID) {
		t.Errorf("inbox printed %q, %v", shown, err)
	}
}

func TestInboxPrintsAQuestionInTheFormThatProgramsRead(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(file, []byte(`{"sessionId":"`+firstID+`","status":"waiting"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ase, output := newProgram(t, protocol.Session{ID: firstID, SessionFile: file})
	go ase.node.Ask(t.Context(), protocol.AskRequest{Session: firstID, Questions: []protocol.Question{{
		Text: "Which size?", Detail: "For the desk", Options: []protocol.Option{{Label: "Small", Description: "Fits"}}, Multiple: true, FreeText: true,
	}}})
	question := openQuestion(t, ase)

	err := ase.run(t.Context(), "inbox", []string{"--json"})

	for _, field := range []string{
		`"address":"question:` + question.ID + `"`, `"session":"` + firstID + `"`, `"text":"Which size?"`, `"detail":"For the desk"`,
		`"options":[{"label":"Small","description":"Fits"}]`, `"multiple":true`, `"free_text":true`,
	} {
		if err != nil || !strings.Contains(output.String(), field) {
			t.Errorf("inbox printed %s without %s, %v", output, field, err)
		}
	}
}

func TestTheOlderNamesListAndReplyStillWork(t *testing.T) {
	const mailbox, answer = "@opr", "UTC."
	ase, output := newProgram(t, protocol.Session{ID: otherID, Branch: "issue-12"})
	if _, err := ase.node.Send(t.Context(), protocol.Message{Target: otherID, From: protocol.Sender{Mailbox: mailbox}, Text: "Which time zone?"}); err != nil {
		t.Fatal(err)
	}
	delivered, err := ase.node.Receive(t.Context(), otherID, false)
	if err != nil || len(delivered) != 1 {
		t.Fatalf("the session received %+v, %v", delivered, err)
	}

	listError := ase.run(t.Context(), "list", nil)
	replyError := ase.run(t.Context(), "reply", []string{delivered[0].ID, answer})

	if listError != nil || !strings.Contains(output.String(), `"sessions":[{"id":"`+otherID+`"`) {
		t.Errorf("list printed %s, %v", output, listError)
	}
	if answers, err := ase.node.Inbox(t.Context(), mailbox); replyError != nil || err != nil || len(answers) != 1 || answers[0].Text != answer {
		t.Errorf("the mailbox has %+v, %v, %v", answers, replyError, err)
	}
}

func openQuestion(t *testing.T, ase program) protocol.Question {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		sessions, err := ase.node.Sessions(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(sessions[0].Questions) > 0 {
			return sessions[0].Questions[0]
		}
	}
	t.Fatal("the question is not open")
	return protocol.Question{}
}

func TestSendRefusesAnUnknownOption(t *testing.T) {
	ase, output := newProgram(t)

	err := ase.send(t.Context(), []string{"--form", "@opr", "issue-12", "hello"})

	if err == nil || !strings.Contains(err.Error(), `no option "--form"`) || output.Len() > 0 {
		t.Errorf("send answered %v and printed %q", err, output)
	}
}

func TestSendAcceptsTheStartOfASessionID(t *testing.T) {
	ase, output := newProgram(t, protocol.Session{ID: otherID, Agent: "claude", Repository: "acme/storefront", Branch: "issue-12", Status: protocol.StatusIdle})

	err := ase.send(t.Context(), []string{otherID[:shortIDLength], "hello"})

	messages, _ := ase.node.Receive(t.Context(), otherID, false)
	if err != nil || len(messages) != 1 || messages[0].Text != "hello" {
		t.Fatalf("send answered %v, and the session received %v", err, messages)
	}
	if expected := "Sent to claude in acme/storefront on issue-12. It is idle, and wakes up to read the message.\n"; output.String() != expected {
		t.Errorf("send printed %q", output)
	}
}

func TestSendRefusesAnAmbiguousStartOfASessionID(t *testing.T) {
	ase, _ := newProgram(t, protocol.Session{ID: firstID}, protocol.Session{ID: secondID})

	err := ase.send(t.Context(), []string{firstID[:shortIDLength], "hello"})

	if err == nil || !strings.Contains(err.Error(), "several sessions") {
		t.Errorf("send answered %v", err)
	}
}

func TestACodexSessionIsToldApartFromOthersInItsProcess(t *testing.T) {
	sender := protocol.Session{ID: secondID, Agent: "codex", ProcessID: os.Getppid()}
	other := protocol.Session{ID: firstID, Agent: "codex", ProcessID: os.Getppid()}
	t.Setenv("CODEX_SESSION_ID", sender.ID)

	current, found, err := currentSession([]protocol.Session{other, sender})

	if err != nil || !found || current.ID != sender.ID {
		t.Fatalf("current = %+v, %t, %v", current, found, err)
	}
}

func TestSendToWorkWithoutASessionNamesTheWorkThatHasOne(t *testing.T) {
	ase, output := newProgram(t, protocol.Session{ID: otherID, Branch: "issue-12"})

	err := ase.send(t.Context(), []string{"isue-12", "hello"})

	if err != nil || !strings.Contains(output.String(), "No session is on isue-12 yet.") || !strings.Contains(output.String(), "Sessions are on: issue-12") {
		t.Errorf("send answered %v and printed %q", err, output)
	}
}

func TestSessionsAreListedWithIDsThatTellThemApart(t *testing.T) {
	var output bytes.Buffer
	sessions := []protocol.Session{
		{ID: firstID, Agent: "codex", Status: protocol.StatusIdle, LastActive: time.Now()},
		{ID: secondID, Agent: "claude", Status: protocol.StatusBusy, LastActive: time.Now()},
	}

	if err := printSessions(&output, sessions, secondID); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(output.String(), "\n")
	if !strings.HasPrefix(lines[1], firstID[:10]+" ") || !strings.HasPrefix(lines[2], secondID[:10]+" ") {
		t.Errorf("the list is\n%s", output.String())
	}
	if strings.Contains(lines[1], "(this session)") || !strings.HasSuffix(lines[2], "(this session)") {
		t.Errorf("the list marks the wrong session:\n%s", output.String())
	}
}

func TestDeviceColumnAppearsOnlyWithSessionsOnOtherDevices(t *testing.T) {
	local := protocol.Session{ID: firstID, Device: "laptop.local"}
	remote := protocol.Session{ID: otherID, Device: "desktop", DeviceID: "d"}
	var alone, together bytes.Buffer

	printSessions(&alone, []protocol.Session{local}, "")
	printSessions(&together, []protocol.Session{local, remote}, "")

	if strings.Contains(alone.String(), "DEVICE") || !strings.Contains(together.String(), "DEVICE") {
		t.Errorf("the lists are\n%s\n%s", alone.String(), together.String())
	}
}

func TestASessionReachedThroughAnotherDeviceNamesBoth(t *testing.T) {
	direct := protocol.Session{Device: "vm", DeviceID: "d"}
	shared := protocol.Session{Device: "vm-2", DeviceID: "e", Through: "laptop.local"}

	if deviceOf(direct) != "vm" || deviceOf(shared) != "vm-2 through laptop" {
		t.Fatalf("direct %q, shared %q", deviceOf(direct), deviceOf(shared))
	}
}

func TestDevicesAreListedWithTheWayTheyWerePaired(t *testing.T) {
	direct := protocol.Device{Name: "vm", Reachable: true}
	shared := protocol.Device{Name: "vm-2", Reachable: true, Through: "laptop"}
	reusable := protocol.Device{Name: "desktop", Reachable: true, Reusable: true}

	if pairing(direct) != "a one-time code" || pairing(shared) != "reached through laptop" || pairing(reusable) != "the reusable code" {
		t.Fatalf("direct %q, shared %q, reusable %q", pairing(direct), pairing(shared), pairing(reusable))
	}
}

func TestEnrollmentNamesCanAlwaysBeRevoked(t *testing.T) {
	ase, output := newProgram(t)
	for _, name := range []string{"-h", "--help"} {
		if !asksForHelp([]string{"revoke", name}) {
			t.Fatal("expected help switch")
		}
		err := ase.device(t.Context(), []string{"invite", "--reusable", "--name", name})
		if err == nil || !strings.Contains(err.Error(), "environment name") || output.Len() != 0 {
			t.Fatalf("inviting %s: %v, %q", name, err, output)
		}
	}
}
