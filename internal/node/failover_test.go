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

func TestForwardedMessagesEndWithOriginalMembership(t *testing.T) {
	for _, reason := range []string{"expiry", "revocation"} {
		t.Run(reason, func(t *testing.T) {
			f := newFabric()
			receiver, worker := f.add(t, "desktop")
			hub, local := f.add(t, "hub")
			joinDevices(t, worker, local)
			if err := worker.TrustHub(t.Context(), "hub"); err != nil {
				t.Fatal(err)
			}
			if err := local.TrustHub(t.Context(), "desktop"); err != nil {
				t.Fatal(err)
			}
			code := cloudCode(t, worker, "codex")
			maintain(t, hub)
			f.asleep.Store(receiver.id, true)
			cloud, asker := cloudMachine(t, f, "cloud", code)
			register(t, asker, "asker", "issue-1")
			register(t, worker, "worker", "issue-2")
			maintain(t, cloud)
			f.asleep.Delete(receiver.id)
			maintain(t, hub, receiver, cloud)
			if _, paired := receiver.nameOf(cloud.id); paired {
				t.Fatal("expected an indirect cloud peer")
			}
			send(t, asker, protocol.Message{Target: "worker", Text: "first", From: protocol.Sender{Session: "asker"}})
			hub.forward(t.Context())
			early := receive(t, worker, "worker")
			if len(early) != 1 || early[0].From.ThroughID != hub.id || !early[0].From.Expires.Equal(cloud.ticket.Proof.Expires()) {
				t.Fatalf("missing original sender deadline: %+v", early)
			}
			send(t, asker, protocol.Message{Target: "worker", Text: "queued"})
			send(t, asker, protocol.Message{Target: "@box@desktop", Text: "mail"})
			hub.forward(t.Context())
			if len(inbox(t, worker, "@box")) != 1 || len(receiver.state.Pending) != 2 {
				t.Fatal("expected both messages on the recipient")
			}
			// Queue a new message and a reply while the only route is unavailable.
			f.asleep.Store(hub.id, true)
			send(t, worker, protocol.Message{Target: "asker", Text: "queued outbound"})
			if err := worker.Reply(t.Context(), protocol.ReplyRequest{Message: early[0].ID, Text: "queued reply"}); err != nil {
				t.Fatal(err)
			}
			if len(receiver.state.Pending) != 4 {
				t.Fatal("missing queued traffic")
			}
			f.asleep.Delete(hub.id)
			if reason == "expiry" {
				receiver.now = func() time.Time { return cloud.ticket.Proof.Expires() }
			} else if err := worker.RevokeCloud(t.Context(), "codex"); err != nil {
				t.Fatal(err)
			}
			if len(inbox(t, worker, "@box")) != 0 || len(receive(t, worker, "worker")) != 0 {
				t.Fatal("inactive membership delivered a queued message")
			}
			if err := worker.Reply(t.Context(), protocol.ReplyRequest{Message: early[0].ID, Text: "late"}); err == nil {
				t.Fatal("reply to inactive origin")
			}
			if _, known := sessionsOn(t, worker)["asker"]; known {
				t.Fatal("advertised inactive session")
			}
			receiver.forward(t.Context())
			if hub.waitsForDevice() {
				t.Fatal("retried a queued message to an inactive destination")
			}
			// The intermediary has neither synchronized nor reached the deadline.
			send(t, asker, protocol.Message{Target: "worker", Text: "late"})
			hub.forward(t.Context())
			if !hub.waitsForDevice() {
				t.Fatal("recipient accepted traffic from a stale hub")
			}
			maintain(t, receiver)
			if len(receiver.state.Pending) != 0 {
				t.Fatal("stale messages retained")
			}
		})
	}
}
