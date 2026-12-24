package node

import (
	"testing"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/protocol"
)

type cloudPair struct {
	*fabric
	primary, backup  *Node
	sender, receiver *Node
	asker, worker    *client.Client
}

func newCloudPair(t *testing.T) cloudPair {
	t.Helper()
	f := newFabric()
	a, first := f.add(t, "laptop")
	b, second := f.add(t, "desktop")
	joinDevices(t, first, second)
	if err := first.TrustHub(t.Context(), "desktop"); err != nil {
		t.Fatal(err)
	}
	if err := second.TrustHub(t.Context(), "laptop"); err != nil {
		t.Fatal(err)
	}
	code := cloudCode(t, first, "codex")
	maintain(t, b)
	sender, asker := cloudMachine(t, f, "sender", code)
	receiver, worker := cloudMachine(t, f, "receiver", code)
	register(t, asker, "asker", "issue-1")
	register(t, worker, "worker", "issue-2")
	maintain(t, sender, receiver, a, b, sender, receiver)
	// The two enrollments race. Use the sender's actual preferred route.
	if sessionsOn(t, asker)["worker"].Through == "desktop" {
		a, b = b, a
	}
	return cloudPair{f, a, b, sender, receiver, asker, worker}
}

func TestCloudReplyUsesAnotherHub(t *testing.T) {
	for _, failure := range []string{"asleep", "lost route"} {
		t.Run(failure, func(t *testing.T) {
			p := newCloudPair(t)
			send(t, p.asker, protocol.Message{Target: "worker", From: protocol.Sender{Session: "asker"}, Text: "Which time zone?"})
			p.primary.forward(t.Context())
			got := receive(t, p.worker, "worker")
			if len(got) != 1 || got[0].From.ThroughID != p.primary.id {
				t.Fatalf("question = %+v", got)
			}

			switch failure {
			case "asleep":
				// No greeting has yet detected the outage.
				p.asleep.Store(p.primary.id, true)
			case "lost route":
				// The original hub can still accept a message but cannot forward it.
				p.asleep.Store(p.sender.id, true)
				maintain(t, p.primary, p.receiver)
				p.asleep.Delete(p.sender.id)
			}
			if err := p.worker.Reply(t.Context(), protocol.ReplyRequest{Message: got[0].ID, Text: "UTC."}); err != nil {
				t.Fatal(err)
			}
			p.backup.forward(t.Context())
			reply := receive(t, p.asker, "asker")
			if len(reply) != 1 || reply[0].InReplyTo != got[0].ID || reply[0].From.ThroughID != p.backup.id {
				t.Fatalf("reply = %+v", reply)
			}
		})
	}
}

func TestCloudFailoverRespectsExplicitRefusal(t *testing.T) {
	p := newCloudPair(t)
	// The sender and backup have not learned of the revocation yet.
	if err := p.primary.revokeCloud("codex"); err != nil {
		t.Fatal(err)
	}
	send(t, p.asker, protocol.Message{Target: "worker", Text: "Refused."})
	if p.backup.waitsForDevice() || !p.sender.waitsForDevice() {
		t.Fatal("retried refused traffic through a stale hub")
	}
}

func TestCloudFailoverKeepsQueuedDestinationAndMessageID(t *testing.T) {
	p := newCloudPair(t)
	p.reachable.Store(false)
	send(t, p.asker, protocol.Message{Target: "issue-2", Text: "Which time zone?"})
	register(t, p.asker, "other", "issue-2")
	if len(receive(t, p.asker, "other")) != 0 {
		t.Fatal("the queued message went to a different device")
	}

	// Both hubs accept the retry, but neither acknowledgement reaches the sender.
	p.reachable.Store(true)
	p.loseAnswers.Store(true)
	p.sender.forward(t.Context())
	p.loseAnswers.Store(false)
	if !p.primary.waitsForDevice() || !p.backup.waitsForDevice() {
		t.Fatal("did not retry the queued message through the other hub")
	}
	p.backup.forward(t.Context())
	p.primary.forward(t.Context())
	maintain(t, p.sender, p.primary, p.backup)
	if got := receive(t, p.worker, "worker"); len(got) != 1 || p.sender.waitsForDevice() {
		t.Fatalf("delivery after retries = %+v", got)
	}
}

func TestCloudFailoverRechecksExpiryBeforeRetry(t *testing.T) {
	p := newCloudPair(t)
	p.asleep.Store(p.primary.id, true)
	deadline := p.sender.ticket.Proof.Expires()
	p.onDial = func() { p.sender.now = func() time.Time { return deadline } }
	send(t, p.asker, protocol.Message{Target: "worker", Text: "Too late."})
	if p.backup.waitsForDevice() || !p.sender.waitsForDevice() {
		t.Fatal("routed a message through an expired membership")
	}
	maintain(t, p.sender)
	if p.sender.waitsForDevice() {
		t.Fatal("retained an expired message")
	}
}
