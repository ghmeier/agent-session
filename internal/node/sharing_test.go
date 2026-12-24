package node

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/protocol"
)

type sharedFabric struct {
	*fabric
	laptopNode, askerNode, workerNode *Node
	laptop, asker, worker             *client.Client
}

func newSharedFabric(t *testing.T) sharedFabric {
	t.Helper()
	shared := sharedFabric{fabric: newFabric()}
	shared.laptopNode, shared.laptop = shared.add(t, "laptop")
	shared.askerNode, shared.asker = shared.add(t, "cloud-a")
	shared.workerNode, shared.worker = shared.add(t, "cloud-b")
	shared.askerNode.device, shared.workerNode.device = "vm", "vm"
	joinDevices(t, shared.laptop, shared.asker)
	joinDevices(t, shared.laptop, shared.worker)
	register(t, shared.asker, "asker", "issue-34-forms")
	register(t, shared.worker, "worker", "issue-12-api")
	shared.settle(t)
	return shared
}

func (shared sharedFabric) settle(t *testing.T) {
	t.Helper()
	maintain(t, shared.laptopNode, shared.askerNode, shared.workerNode, shared.laptopNode)
}

func sessionsOn(t *testing.T, node *client.Client) map[string]protocol.Session {
	t.Helper()
	sessions, err := node.Sessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]protocol.Session{}
	for _, session := range sessions {
		found[session.ID] = session
	}
	return found
}

func inbox(t *testing.T, node *client.Client, mailbox string) []protocol.Message {
	t.Helper()
	messages, err := node.Inbox(t.Context(), mailbox)
	if err != nil {
		t.Fatal(err)
	}
	return messages
}

func TestDevicesPairedWithTheSameDeviceListEachOther(t *testing.T) {
	shared := newSharedFabric(t)
	inbox(t, shared.worker, "@cloud")
	shared.settle(t)

	seen := sessionsOn(t, shared.asker)["worker"]
	mailboxes, err := shared.asker.Mailboxes(t.Context())
	devices := shared.askerNode.listDevices().Devices

	if seen.Device != "vm-2" || seen.Through != "laptop" || seen.Branch != "issue-12-api" {
		t.Errorf("session = %+v", seen)
	}
	if err != nil || !slices.Equal(mailboxes, []string{"@cloud@vm-2"}) {
		t.Errorf("mailboxes = %q, %v", mailboxes, err)
	}
	if !slices.Equal(devices, []protocol.Device{{Name: "laptop", Reachable: true}, {Name: "vm-2", Reachable: true, Through: "laptop"}}) {
		t.Errorf("devices = %+v", devices)
	}
	if own := sessionsOn(t, shared.asker)["asker"]; own.DeviceID != "" {
		t.Errorf("own session = %+v", own)
	}
}

func TestAMessageAndItsAnswerArriveOnceThroughASharedDevice(t *testing.T) {
	for _, from := range []protocol.Sender{{Session: "asker"}, {Mailbox: "@opr"}} {
		for _, target := range []string{"worker", "issue-12"} {
			t.Run(from.Session+from.Mailbox+" to "+target, func(t *testing.T) {
				shared := newSharedFabric(t)

				result := send(t, shared.asker, protocol.Message{Target: target, From: from, Text: "Which time zone?"})
				shared.settle(t)
				question := receive(t, shared.worker, "worker")

				if result.Recipient == nil || result.Recipient.Through != "laptop" || len(question) != 1 {
					t.Fatalf("result %+v, question %+v", result, question)
				}
				if sender := question[0].From; sender.DeviceID != idOf("cloud-a") || sender.Device != "vm-2" || sender.Through != "laptop" {
					t.Fatalf("sender = %+v", sender)
				}

				reply := protocol.ReplyRequest{Message: question[0].ID, From: protocol.Sender{Session: "worker"}, Text: "UTC."}
				if err := shared.worker.Reply(t.Context(), reply); err != nil {
					t.Fatal(err)
				}
				shared.settle(t)
				var answer []protocol.Message
				if from.Mailbox != "" {
					answer = inbox(t, shared.asker, from.Mailbox)
				} else {
					answer = receive(t, shared.asker, from.Session)
				}

				if len(answer) != 1 || answer[0].InReplyTo != question[0].ID || answer[0].From.Through != "laptop" {
					t.Fatalf("answer = %+v", answer)
				}
				if again := receive(t, shared.worker, "worker"); len(again) != 0 {
					t.Fatalf("again = %+v", again)
				}
			})
		}
	}
}

func TestAMessageReachesAMailboxThroughASharedDevice(t *testing.T) {
	shared := newSharedFabric(t)

	send(t, shared.asker, protocol.Message{Target: "@cloud@vm-2", Text: "Dates are in UTC."})
	shared.settle(t)

	if there, between := inbox(t, shared.worker, "@cloud"), inbox(t, shared.laptop, "@cloud"); len(there) != 1 || len(between) != 0 {
		t.Fatalf("there %+v, on the laptop %+v", there, between)
	}
}

func TestAMessageWaitsWhileADeviceOnItsWayIsAsleep(t *testing.T) {
	for _, asleep := range []string{"laptop", "cloud-b"} {
		t.Run(asleep, func(t *testing.T) {
			shared := newSharedFabric(t)
			shared.asleep.Store(idOf(asleep), true)
			send(t, shared.asker, protocol.Message{Target: "worker", Text: "Dates are in UTC."})
			shared.settle(t)
			early := receive(t, shared.worker, "worker")

			shared.asleep.Delete(idOf(asleep))
			shared.settle(t)
			shared.settle(t)

			if arrived := receive(t, shared.worker, "worker"); len(early) != 0 || len(arrived) != 1 {
				t.Fatalf("early %+v, arrived %+v", early, arrived)
			}
		})
	}
}

func TestARepeatedDeliveryThroughASharedDeviceIsIgnored(t *testing.T) {
	shared := newSharedFabric(t)
	shared.loseAnswers.Store(true)
	send(t, shared.asker, protocol.Message{Target: "worker", Text: "Dates are in UTC."})
	shared.laptopNode.forward(t.Context())
	first := receive(t, shared.worker, "worker")

	shared.loseAnswers.Store(false)
	shared.settle(t)
	shared.settle(t)

	if again := receive(t, shared.worker, "worker"); len(first) != 1 || len(again) != 0 {
		t.Fatalf("first %+v, again %+v", first, again)
	}
}

func TestNothingIsSharedOverTwoHops(t *testing.T) {
	shared := newSharedFabric(t)
	farNode, far := shared.add(t, "far")
	joinDevices(t, shared.worker, far)
	register(t, far, "distant", "issue-56")
	maintain(t, farNode)
	shared.settle(t)
	shared.settle(t)
	maintain(t, farNode)

	if _, seen := sessionsOn(t, shared.laptop)["distant"]; !seen {
		t.Error("the laptop does not see a session one hop away")
	}
	if _, seen := sessionsOn(t, shared.asker)["distant"]; seen {
		t.Error("a session is seen over two hops")
	}
	if _, seen := sessionsOn(t, far)["asker"]; seen {
		t.Error("a session is seen over two hops from the other end")
	}
}

func TestADeviceCannotClaimAnotherOriginForItsOwnMessage(t *testing.T) {
	shared := newSharedFabric(t)
	register(t, shared.laptop, "local", "issue-78")
	fromAsker := connect(t, shared.laptopNode.PeerHandler(idOf("cloud-a")))
	claimed := protocol.Sender{Device: "vm-2", DeviceID: idOf("cloud-b")}

	_, toLaptop := fromAsker.Send(t.Context(), protocol.Message{ID: "a1", Target: "local", From: claimed, Text: "Hello."})
	_, passedOn := fromAsker.Send(t.Context(), protocol.Message{ID: "a2", Target: "worker", DeviceID: idOf("cloud-b"), From: claimed, Text: "Hello."})
	shared.settle(t)

	if toLaptop == nil || passedOn == nil {
		t.Errorf("to the laptop: %v, passed on: %v", toLaptop, passedOn)
	}
	if here, there := receive(t, shared.laptop, "local"), receive(t, shared.worker, "worker"); len(here)+len(there) != 0 {
		t.Errorf("here %+v, there %+v", here, there)
	}
}

func TestADirectConnectionReplacesTheSharedOne(t *testing.T) {
	shared := newSharedFabric(t)
	joinDevices(t, shared.worker, shared.asker)
	shared.settle(t)

	sessions, err := shared.asker.Sessions(t.Context())
	send(t, shared.asker, protocol.Message{Target: "worker", Text: "Dates are in UTC."})
	messages := receive(t, shared.worker, "worker")

	if err != nil || len(sessions) != 2 || len(shared.askerNode.listDevices().Devices) != 2 {
		t.Errorf("sessions %+v, %v", sessions, err)
	}
	if len(messages) != 1 || messages[0].From.Through != "" {
		t.Errorf("messages = %+v", messages)
	}
}

func TestAnOlderDeviceIsNotShared(t *testing.T) {
	shared := newSharedFabric(t)
	status := shared.laptopNode.remote[idOf("cloud-b")]
	status.AcceptsPassedOn = false
	shared.laptopNode.remote[idOf("cloud-b")] = status

	maintain(t, shared.askerNode)

	if _, seen := sessionsOn(t, shared.asker)["worker"]; seen {
		t.Error("a device that cannot answer through another one is shared")
	}
	if _, seen := sessionsOn(t, shared.laptop)["worker"]; !seen {
		t.Error("the older device is gone from the one it is paired with")
	}
}

func TestRemovingOrRevokingEndsSharingAndDropsWhatWaits(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, laptop *client.Client) error{
		"remove the sender":    func(t *testing.T, laptop *client.Client) error { return laptop.RemoveDevice(t.Context(), "vm") },
		"remove the recipient": func(t *testing.T, laptop *client.Client) error { return laptop.RemoveDevice(t.Context(), "vm-2") },
		"revoke": func(t *testing.T, laptop *client.Client) error {
			return laptop.Revoke(t.Context())
		},
	} {
		t.Run(name, func(t *testing.T) {
			shared := newSharedFabric(t)
			for index := range shared.laptopNode.state.Devices {
				shared.laptopNode.state.Devices[index].Temporary = true
				shared.laptopNode.state.Devices[index].LastSeen = shared.laptopNode.now()
			}
			shared.asleep.Store(idOf("cloud-b"), true)
			send(t, shared.asker, protocol.Message{Target: "worker", Text: "Dates are in UTC."})
			if !shared.laptopNode.waitsForDevice() {
				t.Fatal("the message does not wait on the laptop")
			}

			if err := end(t, shared.laptop); err != nil {
				t.Fatal(err)
			}
			shared.asleep.Delete(idOf("cloud-b"))
			shared.settle(t)

			if shared.laptopNode.waitsForDevice() || len(receive(t, shared.worker, "worker")) != 0 {
				t.Error("the message was kept")
			}
			if _, seen := sessionsOn(t, shared.asker)["worker"]; seen {
				t.Error("the session is still shared")
			}
		})
	}
}

func TestRemovingTheSharedDeviceEndsWhatItBrought(t *testing.T) {
	shared := newSharedFabric(t)
	send(t, shared.asker, protocol.Message{Target: "worker", From: protocol.Sender{Session: "asker"}, Text: "Which time zone?"})
	shared.settle(t)
	question := receive(t, shared.worker, "worker")[0]

	if err := shared.worker.RemoveDevice(t.Context(), "laptop"); err != nil {
		t.Fatal(err)
	}

	reply := protocol.ReplyRequest{Message: question.ID, From: protocol.Sender{Session: "worker"}, Text: "UTC."}
	if err := shared.worker.Reply(t.Context(), reply); err == nil {
		t.Error("the answer has no way back but was accepted")
	}
	if sessions := sessionsOn(t, shared.worker); len(sessions) != 1 {
		t.Errorf("sessions = %+v", sessions)
	}
}

func TestARemovedDeviceDoesNotComeBackThroughAnother(t *testing.T) {
	shared := newSharedFabric(t)
	joinDevices(t, shared.worker, shared.asker)
	shared.settle(t)
	if err := shared.laptop.RemoveDevice(t.Context(), "vm"); err != nil {
		t.Fatal(err)
	}
	register(t, shared.laptop, "local", "issue-78")
	shared.settle(t)
	fromWorker := connect(t, shared.laptopNode.PeerHandler(idOf("cloud-b")))
	passedOn := protocol.Message{ID: "a1", Target: "local", From: protocol.Sender{DeviceID: idOf("cloud-a")}, Text: "Hello."}

	if _, err := fromWorker.Send(t.Context(), passedOn); err != nil {
		t.Fatal(err)
	}

	if _, seen := sessionsOn(t, shared.laptop)["asker"]; seen {
		t.Error("the removed device is listed")
	}
	if messages := receive(t, shared.laptop, "local"); len(messages) != 0 {
		t.Errorf("messages = %+v", messages)
	}
}

func TestARefusedMessageDoesNotHoldUpTheOthers(t *testing.T) {
	shared := newSharedFabric(t)
	register(t, shared.laptop, "local", "issue-78")
	shared.reachable.Store(false)
	send(t, shared.asker, protocol.Message{Target: "worker", Text: "Refused."})
	send(t, shared.asker, protocol.Message{Target: "@opr@laptop", Text: "Accepted."})
	if err := shared.laptop.RemoveDevice(t.Context(), "vm-2"); err != nil {
		t.Fatal(err)
	}

	shared.reachable.Store(true)
	shared.settle(t)

	if messages := inbox(t, shared.laptop, "@opr"); len(messages) != 1 || !strings.Contains(messages[0].Text, "Accepted") {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestAMachineThatJoinsByItselfHasTheSameNameOnEveryDevice(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	code := inviteReusably(t, laptop)
	firstNode, first := fabric.add(t, "vm")
	secondNode, second := fabric.add(t, "other")
	secondNode.device = "vm"
	register(t, first, "early", "issue-12")
	firstNode.standingCode, secondNode.standingCode = code, code
	maintain(t, firstNode, secondNode, laptopNode, firstNode)
	register(t, second, "worker", "issue-34")
	maintain(t, laptopNode, firstNode)

	firstName, secondName := nameAfterJoining("vm"), nameAfterJoining("other")
	here, there := sessionsOn(t, laptop), sessionsOn(t, first)

	if names := deviceNames(laptopNode); !slices.Equal(names, []string{firstName, secondName}) {
		t.Errorf("the laptop's devices = %q", names)
	}
	if here["early"].Device != firstName || there["early"].Device != firstName {
		t.Errorf("the first session is on %q and %q", here["early"].Device, there["early"].Device)
	}
	if here["worker"].Device != secondName || there["worker"].Device != secondName {
		t.Errorf("the second session is on %q and %q", here["worker"].Device, there["worker"].Device)
	}
}

func TestBothSidesKnowTheReusableCodeButOnlyTheInviterForgets(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	desktopNode, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	cloudNode, _ := fabric.add(t, "cloud")
	cloudNode.standingCode = inviteReusably(t, laptop)
	maintain(t, cloudNode)

	onCloud, onDesktop := cloudNode.listDevices().Devices[0], desktopNode.listDevices().Devices[0]
	onLaptop := laptopNode.listDevices().Devices[1]
	fabric.reachable.Store(false)
	cloudNode.now = func() time.Time { return time.Now().Add(messageLifetime + time.Hour) }
	maintain(t, cloudNode)

	if !onCloud.Reusable || onCloud.Temporary || !onLaptop.Reusable || !onLaptop.Temporary || onDesktop.Reusable {
		t.Errorf("on the cloud %+v, on the laptop %+v, on the desktop %+v", onCloud, onLaptop, onDesktop)
	}
	if names := deviceNames(cloudNode); !slices.Equal(names, []string{"laptop"}) {
		t.Errorf("after 7 days the cloud knows %q", names)
	}
}

func TestWhatTheUserTypedStaysOnItsDeviceUntilItIsSent(t *testing.T) {
	shared := newSharedFabric(t)
	words := &protocol.UserWords{Text: "Yes, go"}
	if err := shared.worker.Register(t.Context(), protocol.Session{ID: "worker", LastAnswer: "Shall I?", UserWords: words}); err != nil {
		t.Fatal(err)
	}
	shared.settle(t)

	for _, session := range []protocol.Session{sessionsOn(t, shared.laptop)["worker"], sessionsOn(t, shared.asker)["worker"]} {
		if session.ID == "" || session.UserWords != nil || session.LastAnswer != "" {
			t.Errorf("session = %+v", session)
		}
	}
	send(t, shared.worker, protocol.Message{Target: "asker", Text: "Release it.", UserWords: words})
	shared.settle(t)
	messages, err := shared.asker.Receive(t.Context(), "asker", false)

	if err != nil || len(messages) != 1 || messages[0].UserWords == nil || messages[0].UserWords.Text != words.Text {
		t.Errorf("messages = %+v, %v", messages, err)
	}
}
