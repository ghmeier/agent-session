package node

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

func connect(t *testing.T, handler http.Handler, reachable *atomic.Bool) *client.Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return client.New(func(ctx context.Context) (net.Conn, error) {
		if reachable != nil && !reachable.Load() {
			return nil, errors.New("asleep")
		}
		return net.Dial("tcp", listener.Addr().String())
	})
}

func newNode(t *testing.T, device string, peers map[string]*client.Client) *Node {
	t.Helper()
	node, err := New(device, t.TempDir(), peers)
	if err != nil {
		t.Fatal(err)
	}
	node.running = func() (process.Table, error) { return process.Table{7: {ID: 7, Name: "claude"}}, nil }
	return node
}

func register(t *testing.T, node *client.Client, id, branch string) {
	t.Helper()
	if err := node.Register(t.Context(), protocol.Session{ID: id, Branch: branch, Status: protocol.StatusBusy}); err != nil {
		t.Fatal(err)
	}
}

func send(t *testing.T, node *client.Client, message protocol.Message) protocol.SendResult {
	t.Helper()
	result, err := node.Send(t.Context(), message)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func receive(t *testing.T, node *client.Client, session string) []protocol.Message {
	t.Helper()
	messages, err := node.Receive(t.Context(), session, false)
	if err != nil {
		t.Fatal(err)
	}
	return messages
}

func pair(t *testing.T, reachable *atomic.Bool) (laptop, desktop *client.Client, laptopNode *Node) {
	t.Helper()
	laptopNode, desktopNode := newNode(t, "laptop", nil), newNode(t, "desktop", nil)
	laptopNode.peers = map[string]*client.Client{"desktop": connect(t, desktopNode.PeerHandler("laptop"), reachable)}
	desktopNode.peers = map[string]*client.Client{"laptop": connect(t, laptopNode.PeerHandler("desktop"), reachable)}
	return connect(t, laptopNode.LocalHandler(), nil), connect(t, desktopNode.LocalHandler(), nil), laptopNode
}

func TestAMessageAndItsAnswerTravelTheSameWayOnOneDeviceAndAcrossTwo(t *testing.T) {
	alone := connect(t, newNode(t, "laptop", nil).LocalHandler(), nil)
	reachable := &atomic.Bool{}
	reachable.Store(true)
	laptop, desktop, _ := pair(t, reachable)
	tests := []struct {
		name           string
		here, there    *client.Client
		senderDevice   string
		answererDevice string
	}{
		{"one device", alone, alone, "", ""},
		{"two devices", laptop, desktop, "laptop", "desktop"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			register(t, test.here, "asker", "issue-34-forms")
			register(t, test.there, "worker", "issue-12-api")

			result := send(t, test.here, protocol.Message{Target: "issue-12", From: protocol.Sender{Session: "asker"}, Text: "Which time zone?"})
			question := receive(t, test.there, "worker")

			if result.Recipient == nil || result.Recipient.ID != "worker" || len(question) != 1 || question[0].From.Device != test.senderDevice {
				t.Fatalf("result %+v, question %+v", result, question)
			}

			err := test.there.Reply(t.Context(), protocol.ReplyRequest{Message: question[0].ID, From: protocol.Sender{Session: "worker"}, Text: "UTC."})
			answer := receive(t, test.here, "asker")

			if err != nil || len(answer) != 1 || answer[0].InReplyTo != question[0].ID || answer[0].From.Device != test.answererDevice {
				t.Fatalf("answer %+v, %v", answer, err)
			}
		})
	}
}

func TestAMessageForADeviceThatIsAsleepArrivesOnceWhenItWakes(t *testing.T) {
	reachable := &atomic.Bool{}
	laptop, desktop, laptopNode := pair(t, reachable)
	register(t, desktop, "worker", "issue-12-api")
	send(t, laptop, protocol.Message{Target: "issue-12", Text: "Dates are in UTC."})

	reachable.Store(true)
	for range 2 {
		if _, err := laptopNode.maintain(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	if messages := receive(t, desktop, "worker"); len(messages) != 1 {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestAPeerCannotReceiveOrRegister(t *testing.T) {
	node := newNode(t, "laptop", nil)
	register(t, connect(t, node.LocalHandler(), nil), "worker", "issue-12-api")
	peer := connect(t, node.PeerHandler("desktop"), nil)

	_, receiveError := peer.Receive(t.Context(), "worker", false)
	registerError := peer.Register(t.Context(), protocol.Session{ID: "other"})

	if receiveError == nil || registerError == nil {
		t.Fatalf("receive: %v, register: %v", receiveError, registerError)
	}
}

func TestAMessageForWorkGoesToTheFirstSessionThatStartsOnIt(t *testing.T) {
	node := connect(t, newNode(t, "laptop", nil).LocalHandler(), nil)
	result := send(t, node, protocol.Message{Target: "issue-12", Text: "Dates are in UTC."})

	register(t, node, "bystander", "issue-34")
	register(t, node, "worker", "issue-12-api")

	if result.Recipient != nil || len(receive(t, node, "bystander")) != 0 || len(receive(t, node, "worker")) != 1 {
		t.Fatalf("result = %+v", result)
	}
}

func TestReceiveDeliversOnceToHooksThatRunTogether(t *testing.T) {
	node := connect(t, newNode(t, "laptop", nil).LocalHandler(), nil)
	register(t, node, "worker", "issue-12")
	send(t, node, protocol.Message{Target: "worker", Text: "Dates are in UTC."})
	var delivered atomic.Int32
	var group sync.WaitGroup

	for range 10 {
		group.Go(func() {
			messages, err := node.Receive(t.Context(), "worker", false)
			if err != nil {
				t.Error(err)
			}
			delivered.Add(int32(len(messages)))
		})
	}
	group.Wait()

	if delivered.Load() != 1 {
		t.Fatalf("delivered %d times", delivered.Load())
	}
}

func TestAWaitEndsQuietlyWhenItIsNoLongerNeeded(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, node *client.Client){
		"the session works again": func(t *testing.T, node *client.Client) { register(t, node, "worker", "issue-12") },
		"the session ended": func(t *testing.T, node *client.Client) {
			if err := node.End(t.Context(), "worker"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			served := newNode(t, "laptop", nil)
			node := connect(t, served.LocalHandler(), nil)
			register(t, node, "worker", "issue-12")
			ended := make(chan error, 1)
			go func() {
				messages, err := node.Receive(t.Context(), "worker", true)
				if len(messages) > 0 {
					err = errors.New("it received a message")
				}
				ended <- err
			}()
			waitUntilIdle(t, served)

			change(t, node)

			select {
			case err := <-ended:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("it kept waiting")
			}
		})
	}
}

func waitUntilIdle(t *testing.T, node *Node) {
	t.Helper()
	for range 500 {
		if node.ownSessions()[0].Status == protocol.StatusIdle {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the session never became idle")
}

func TestAMessageStaysWhenTheWaitingHookIsGone(t *testing.T) {
	served := newNode(t, "laptop", nil)
	node := connect(t, served.LocalHandler(), nil)
	register(t, node, "worker", "issue-12")
	waiting, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() {
		served.receive(waiting, "worker", true)
		close(ended)
	}()
	waitUntilIdle(t, served)
	stop()
	<-ended

	send(t, node, protocol.Message{Target: "worker", Text: "Dates are in UTC."})

	if messages := receive(t, node, "worker"); len(messages) != 1 {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestMaintainForgetsEndedProcessesAndOldMessages(t *testing.T) {
	node := newNode(t, "laptop", nil)
	for _, session := range []protocol.Session{
		{ID: "running", ProcessID: 7, ProcessName: "claude"},
		{ID: "ended", ProcessID: 8, ProcessName: "claude"},
		{ID: "replaced by another program", ProcessID: 7, ProcessName: "codex"},
	} {
		if err := node.register(session); err != nil {
			t.Fatal(err)
		}
	}
	if err := node.accept(protocol.Message{ID: "old", Target: "running", SentAt: time.Now().Add(-messageLifetime - time.Minute)}); err != nil {
		t.Fatal(err)
	}

	_, err := node.maintain(t.Context())

	sessions := node.ownSessions()
	if err != nil || len(sessions) != 1 || sessions[0].ID != "running" || len(node.state.Pending) != 0 {
		t.Fatalf("sessions %+v, pending %+v, %v", sessions, node.state.Pending, err)
	}
}

func TestANodeKeepsMessagesAcrossARestart(t *testing.T) {
	directory := t.TempDir()
	before, err := New("laptop", directory, nil)
	if err != nil {
		t.Fatal(err)
	}
	send(t, connect(t, before.LocalHandler(), nil), protocol.Message{Target: "issue-12", Text: "Dates are in UTC."})

	after, err := New("laptop", directory, nil)

	if err != nil || len(after.state.Pending) != 1 {
		t.Fatalf("%v", err)
	}
}

func TestAnAnswerToSomeoneOutsideASessionBecomesTheSessionsLastReply(t *testing.T) {
	node := connect(t, newNode(t, "laptop", nil).LocalHandler(), nil)
	register(t, node, "worker", "issue-12")
	send(t, node, protocol.Message{Target: "worker", Text: "Which time zone?"})
	question := receive(t, node, "worker")[0]

	err := node.Reply(t.Context(), protocol.ReplyRequest{Message: question.ID, From: protocol.Sender{Session: "worker"}, Text: "UTC."})

	sessions, listError := node.Sessions(t.Context())
	if err != nil || listError != nil || sessions[0].LastReply == nil || !strings.Contains(sessions[0].LastReply.Text, "UTC") {
		t.Fatalf("%v, %v, %+v", err, listError, sessions)
	}
}

func TestAMailboxKeepsTheAnswersToItsMessages(t *testing.T) {
	const mailbox = "@opr"
	node := connect(t, newNode(t, "laptop", nil).LocalHandler(), nil)
	register(t, node, "worker", "add-@opr-support")
	send(t, node, protocol.Message{Target: "worker", From: protocol.Sender{Mailbox: mailbox}, Text: "Which time zone?"})
	question := receive(t, node, "worker")[0]

	err := node.Reply(t.Context(), protocol.ReplyRequest{Message: question.ID, From: protocol.Sender{Session: "worker"}, Text: "UTC."})

	for range 2 {
		messages, inboxError := node.Inbox(t.Context(), mailbox)
		if err != nil || inboxError != nil || len(messages) != 1 || messages[0].InReplyTo != question.ID || messages[0].From.Session != "worker" {
			t.Fatalf("%v, %v, %+v", err, inboxError, messages)
		}
	}
	if taken := receive(t, node, "worker"); len(taken) != 0 {
		t.Fatalf("the session took %+v", taken)
	}
}
