package node

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

func connect(t *testing.T, handler http.Handler) *client.Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return client.New(func(ctx context.Context) (net.Conn, error) {
		return net.Dial("tcp", listener.Addr().String())
	})
}

func newNode(t *testing.T, device string) *Node {
	t.Helper()
	node, err := New(device, t.TempDir())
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

type fabric struct {
	mutex       sync.Mutex
	nodes       map[string]*Node
	reachable   atomic.Bool
	onDial      func()
	addresses   map[string][]string
	loseAnswers atomic.Bool
	asleep      sync.Map
}

type fabricNetwork struct {
	*testing.T
	fabric *fabric
	id     string
	stops  *atomic.Int64
}

func (network fabricNetwork) Start(string) (string, error) { return network.id, nil }
func (network fabricNetwork) Addresses() []string          { return network.fabric.addresses[network.id] }
func (network fabricNetwork) Stop()                        { network.stops.Add(1) }

type answerless struct{ http.ResponseWriter }

func (answerless) Write([]byte) (int, error) { return 0, errors.New("the connection was lost") }
func (answerless) WriteHeader(int)           {}

func (network fabricNetwork) Dial(_ context.Context, device string, _ protocol.Route) (net.Conn, error) {
	if network.fabric.onDial != nil {
		network.fabric.onDial()
	}
	network.fabric.mutex.Lock()
	defer network.fabric.mutex.Unlock()
	target := network.fabric.nodes[device]
	if _, asleep := network.fabric.asleep.Load(device); asleep || target == nil || !network.fabric.reachable.Load() {
		return nil, errors.New("asleep")
	}
	here, there := net.Pipe()
	listener := &deviceListener{connections: make(chan net.Conn, 1), closed: make(chan struct{})}
	listener.connections <- there
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if network.fabric.loseAnswers.Load() {
			target.PeerHandler(network.id).ServeHTTP(answerless{writer}, request)
			panic(http.ErrAbortHandler)
		}
		target.PeerHandler(network.id).ServeHTTP(writer, request)
	})}
	go server.Serve(singleListener{listener})
	network.Cleanup(func() { close(listener.closed) })
	return here, nil
}

type singleListener struct{ *deviceListener }

func (singleListener) Close() error   { return nil }
func (singleListener) Addr() net.Addr { return &net.UnixAddr{} }

func newFabric() *fabric {
	fabric := &fabric{nodes: map[string]*Node{}}
	fabric.reachable.Store(true)
	return fabric
}

func idOf(name string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(name))) }

func (fabric *fabric) add(t *testing.T, name string) (*Node, *client.Client) {
	t.Helper()
	node := newNode(t, name)
	id := idOf(name)
	node.network = fabricNetwork{T: t, fabric: fabric, id: id, stops: &atomic.Int64{}}
	fabric.nodes[id] = node
	return node, connect(t, node.LocalHandler())
}

func nameAfterJoining(name string) string { return "cloud-" + idOf(name)[:4] }

func joinDevices(t *testing.T, inviter, joiner *client.Client) (code string) {
	t.Helper()
	invitation, err := inviter.Invite(t.Context(), protocol.InviteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := joiner.Join(t.Context(), invitation.Code); err != nil {
		t.Fatal(err)
	}
	return invitation.Code
}

func maintain(t *testing.T, nodes ...*Node) {
	t.Helper()
	for _, node := range nodes {
		if _, err := node.maintain(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAMessageAndItsAnswerTravelTheSameWayOnOneDeviceAndAcrossTwo(t *testing.T) {
	for _, devices := range []int{1, 2} {
		for _, from := range []protocol.Sender{{Session: "asker"}, {Mailbox: "@opr"}} {
			t.Run(fmt.Sprintf("%d from %+v", devices, from), func(t *testing.T) {
				fabric := newFabric()
				hereNode, here := fabric.add(t, "laptop")
				there, senderDevice, answererDevice := here, "", ""
				if devices == 2 {
					_, there = fabric.add(t, "desktop")
					joinDevices(t, here, there)
					senderDevice, answererDevice = "laptop", "desktop"
				}
				register(t, here, "asker", "issue-34-forms")
				register(t, there, "worker", "issue-12-api")
				maintain(t, hereNode)

				result := send(t, here, protocol.Message{Target: "issue-12", From: from, Text: "Which time zone?"})
				question := receive(t, there, "worker")

				if result.Recipient == nil || result.Recipient.ID != "worker" || len(question) != 1 || question[0].From.Device != senderDevice {
					t.Fatalf("result %+v, question %+v", result, question)
				}

				err := there.Reply(t.Context(), protocol.ReplyRequest{Message: question[0].ID, From: protocol.Sender{Session: "worker"}, Text: "UTC."})
				var answer []protocol.Message
				if from.Mailbox == "" {
					answer = receive(t, here, from.Session)
				} else if answer, err = here.Inbox(t.Context(), from.Mailbox); err != nil {
					t.Fatal(err)
				}

				if err != nil || len(answer) != 1 || answer[0].InReplyTo != question[0].ID || answer[0].From.Device != answererDevice {
					t.Fatalf("answer %+v, %v", answer, err)
				}
			})
		}
	}
}

func TestAMessageForADeviceThatIsAsleepArrivesOnceWhenItWakes(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	register(t, desktop, "worker", "issue-12-api")
	fabric.reachable.Store(false)
	send(t, laptop, protocol.Message{Target: "issue-12", Text: "Dates are in UTC."})
	maintain(t, laptopNode)

	fabric.reachable.Store(true)
	maintain(t, laptopNode, laptopNode)

	if messages := receive(t, desktop, "worker"); len(messages) != 1 {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestAMessageFromOneDeviceIsNotPassedOnToAThird(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	_, server := fabric.add(t, "server")
	joinDevices(t, laptop, desktop)
	joinDevices(t, laptop, server)
	register(t, server, "worker", "issue-12-api")
	maintain(t, laptopNode)
	fromDesktop := connect(t, laptopNode.PeerHandler(idOf("desktop")))

	if _, err := fromDesktop.Send(t.Context(), protocol.Message{ID: "a1", Target: "worker", Text: "Hello."}); err != nil {
		t.Fatal(err)
	}
	maintain(t, laptopNode)

	if messages := receive(t, server, "worker"); len(messages) != 0 {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestAMessageWhoseAnswerIsLostIsNotAlsoGivenToASessionHere(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	register(t, desktop, "there", "issue-12-api")
	maintain(t, laptopNode)
	fabric.loseAnswers.Store(true)
	send(t, laptop, protocol.Message{Target: "issue-12", Text: "Dates are in UTC."})
	register(t, laptop, "here", "issue-12-forms")

	here, there := receive(t, laptop, "here"), receive(t, desktop, "there")

	if len(here) != 0 || len(there) != 1 {
		t.Fatalf("here %+v, there %+v", here, there)
	}
}

func TestRemovingADeviceDropsWhatWaitsForItAndBlocksAnswersToIt(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	desktopNode, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	register(t, laptop, "worker", "issue-12-api")
	maintain(t, desktopNode)
	send(t, desktop, protocol.Message{Target: "issue-12", From: protocol.Sender{Mailbox: "@opr"}, Text: "Which time zone?"})
	question := receive(t, laptop, "worker")[0]
	answer := protocol.ReplyRequest{Message: question.ID, From: protocol.Sender{Session: "worker"}, Text: "UTC."}
	fabric.reachable.Store(false)
	if err := laptop.Reply(t.Context(), answer); err != nil {
		t.Fatal(err)
	}
	if !laptopNode.waitsForDevice() {
		t.Fatal("the answer does not wait for the device")
	}
	fabric.reachable.Store(true)

	if err := laptop.RemoveDevice(t.Context(), "desktop"); err != nil {
		t.Fatal(err)
	}

	if laptopNode.waitsForDevice() {
		t.Error("the answer still waits for a device that was removed")
	}
	if err := laptop.Reply(t.Context(), answer); err == nil {
		t.Error("a device that was removed can be answered")
	}
}

func TestPairingCanBeRepeatedByTheSameDeviceWhenTheAnswerWasLost(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	desktopNode, desktop := fabric.add(t, "desktop")
	invitation, err := laptop.Invite(t.Context(), protocol.InviteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	fabric.loseAnswers.Store(true)
	if _, err := desktop.Join(t.Context(), invitation.Code); err == nil {
		t.Fatal("the lost answer was not reported")
	}
	fabric.loseAnswers.Store(false)

	if _, err := desktop.Join(t.Context(), invitation.Code); err != nil {
		t.Fatal(err)
	}

	if here, there := len(laptopNode.devices()), len(desktopNode.devices()); here != 1 || there != 1 {
		t.Fatalf("laptop has %d devices and desktop %d", here, there)
	}
	if err := laptop.RemoveDevice(t.Context(), "desktop"); err != nil {
		t.Fatal(err)
	}
	if _, err := desktop.Join(t.Context(), invitation.Code); err == nil {
		t.Fatal("a removed device came back with its old invitation")
	}
}

func TestAnInvitationWorksOnceAndNotAfterItExpires(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	_, stranger := fabric.add(t, "stranger")
	used := joinDevices(t, laptop, desktop)
	expired, err := laptop.Invite(t.Context(), protocol.InviteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	laptopNode.now = func() time.Time { return time.Now().Add(invitationLifetime + time.Second) }

	guessed, err := encodeInvitation(idOf("laptop"), strings.Repeat("A", secretLength), protocol.Route{})
	if err != nil {
		t.Fatal(err)
	}
	for name, code := range map[string]string{"used": used, "expired": expired.Code, "guessed": guessed} {
		if _, err := stranger.Join(t.Context(), code); err == nil {
			t.Errorf("a stranger joined with a code that was %s", name)
		}
	}

	if devices := laptopNode.devices(); len(devices) != 1 || devices[0].Name != "desktop" {
		t.Fatalf("devices = %+v", devices)
	}
}

func TestOnlyAPairedDeviceMaySeeSessionsOrSendAndNoDeviceMayDoMore(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	register(t, laptop, "worker", "issue-12-api")
	calls := map[string]func(peer *client.Client) error{
		"greet": func(peer *client.Client) error {
			_, err := peer.Greet(t.Context(), protocol.Greeting{})
			return err
		},
		"send": func(peer *client.Client) error {
			_, err := peer.Send(t.Context(), protocol.Message{ID: "a1", Target: "worker", Text: "Hello."})
			return err
		},
		"receive": func(peer *client.Client) error {
			_, err := peer.Receive(t.Context(), "worker", false)
			return err
		},
		"register": func(peer *client.Client) error {
			return peer.Register(t.Context(), protocol.Session{ID: "other"})
		},
		"inbox": func(peer *client.Client) error {
			_, err := peer.Inbox(t.Context(), "@opr")
			return err
		},
		"invite": func(peer *client.Client) error {
			_, err := peer.Invite(t.Context(), protocol.InviteRequest{})
			return err
		},
	}
	paired := connect(t, laptopNode.PeerHandler(idOf("desktop")))
	stranger := connect(t, laptopNode.PeerHandler(idOf("stranger")))

	for name, call := range calls {
		if err := call(stranger); err == nil {
			t.Errorf("a stranger may %s", name)
		}
		if err := call(paired); (err == nil) != (name == "greet" || name == "send") {
			t.Errorf("a paired device: %s gives %v", name, err)
		}
	}

	if err := laptop.RemoveDevice(t.Context(), "desktop"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"greet", "send"} {
		if err := calls[name](paired); err == nil {
			t.Errorf("a removed device may %s", name)
		}
	}
}

func TestADeviceLearnsWhichSessionsAnotherHasButNotWhereTheyRun(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	session := protocol.Session{ID: "worker", Branch: "issue-12", Directory: "/home/alice/storefront", ProcessID: 7, ProcessName: "claude"}
	if err := desktop.Register(t.Context(), session); err != nil {
		t.Fatal(err)
	}

	maintain(t, laptopNode)

	sessions, err := laptop.Sessions(t.Context())
	if err != nil || len(sessions) != 1 || sessions[0].Branch != session.Branch || sessions[0].Device != "desktop" || sessions[0].Directory != "" || sessions[0].ProcessID != 0 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
}

func TestJoiningADeviceThatCannotBeReachedSaysWhatBothNeed(t *testing.T) {
	fabric := newFabric()
	_, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	invitation, err := laptop.Invite(t.Context(), protocol.InviteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	fabric.reachable.Store(false)

	_, err = desktop.Join(t.Context(), invitation.Code)

	if err == nil || !strings.Contains(err.Error(), "same network") {
		t.Fatalf("err = %v", err)
	}
}

func TestUpkeepLeavesTheConnectorRunningWhileADeviceJoins(t *testing.T) {
	fabric := newFabric()
	_, laptop := fabric.add(t, "laptop")
	desktopNode, desktop := fabric.add(t, "desktop")
	stops := desktopNode.network.(fabricNetwork).stops
	fabric.onDial = func() {
		if err := desktopNode.keepConnected(); err != nil {
			t.Error(err)
		}
	}

	joinDevices(t, laptop, desktop)

	if stops.Load() != 0 {
		t.Fatalf("the connector was stopped %d times", stops.Load())
	}
}

func TestDevicesThatShareANameStayApart(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	node, other := fabric.add(t, "other")
	node.device = "laptop"

	joinDevices(t, laptop, other)

	if name := laptopNode.devices()[0].Name; name != "laptop-2" {
		t.Fatalf("name = %q", name)
	}
}

func TestPairedDevicesKnowEachOthersCurrentAddresses(t *testing.T) {
	fabric := newFabric()
	fabric.addresses = map[string][]string{idOf("laptop"): {"192.0.2.1:4000"}, idOf("desktop"): {"192.0.2.2:4000"}}
	laptopNode, laptop := fabric.add(t, "laptop")
	desktopNode, desktop := fabric.add(t, "desktop")
	check := func(when string) {
		t.Helper()
		here, there := desktopNode.devices()[0].Addresses, laptopNode.devices()[0].Addresses
		if !slices.Equal(here, fabric.addresses[idOf("laptop")]) || !slices.Equal(there, fabric.addresses[idOf("desktop")]) {
			t.Fatalf("%s: desktop knows %v and laptop knows %v", when, here, there)
		}
	}

	joinDevices(t, laptop, desktop)
	check("after pairing")

	fabric.addresses[idOf("desktop")] = []string{"192.0.2.3:4000"}
	maintain(t, desktopNode)
	check("after a move")
}

func TestJoiningTakesOverTheRelay(t *testing.T) {
	const relay = "https://relay.example.com"
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	desktopNode, desktop := fabric.add(t, "desktop")
	if err := laptop.SetRelay(t.Context(), relay); err != nil {
		t.Fatal(err)
	}

	joinDevices(t, laptop, desktop)

	if desktopNode.relay() != relay || desktopNode.devices()[0].Relay != relay || laptopNode.devices()[0].Relay != relay {
		t.Fatalf("desktop %q %+v, laptop %+v", desktopNode.relay(), desktopNode.devices(), laptopNode.devices())
	}
}

func TestAMessageForWorkGoesToTheFirstSessionThatStartsOnIt(t *testing.T) {
	node := connect(t, newNode(t, "laptop").LocalHandler())
	result := send(t, node, protocol.Message{Target: "issue-12", Text: "Dates are in UTC."})

	register(t, node, "bystander", "issue-34")
	register(t, node, "worker", "issue-12-api")

	if result.Recipient != nil || len(receive(t, node, "bystander")) != 0 || len(receive(t, node, "worker")) != 1 {
		t.Fatalf("result = %+v", result)
	}
}

func TestAMessageGoesToTheBranchOnAnotherDeviceBeforeASessionHereThatOnlyNamedTheWork(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	planner := protocol.Session{ID: "planner", Branch: "main", Status: protocol.StatusIdle, Mentions: protocol.MentionsIn(".apl/plan/issue-12.md")}
	if err := laptop.Register(t.Context(), planner); err != nil {
		t.Fatal(err)
	}
	register(t, desktop, "builder", "issue-12")
	maintain(t, laptopNode)

	send(t, laptop, protocol.Message{Target: "issue-12", Text: "Dates are in UTC."})

	if here, there := receive(t, laptop, planner.ID), receive(t, desktop, "builder"); len(here) != 0 || len(there) != 1 {
		t.Fatalf("the planner got %+v and the builder got %+v", here, there)
	}
}

func TestReceiveDeliversOnceToHooksThatRunTogether(t *testing.T) {
	node := connect(t, newNode(t, "laptop").LocalHandler())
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

func TestAWaitOutlastsABlockedTurnAndDeliversOnceTheSessionIsIdle(t *testing.T) {
	served := newNode(t, "laptop")
	node := connect(t, served.LocalHandler())
	setStatus(t, node, "worker", protocol.StatusIdle)
	received := make(chan []protocol.Message, 1)
	go func() {
		messages, _ := node.Receive(t.Context(), "worker", true)
		received <- messages
	}()
	waitUntilWaiting(t, served, "worker", 1)
	setStatus(t, node, "worker", protocol.StatusBlocked)
	sent := protocol.Message{Target: "worker", Text: "Dates are in UTC."}
	send(t, node, sent)
	select {
	case messages := <-received:
		t.Fatalf("a blocked session received %+v", messages)
	case <-time.After(100 * time.Millisecond):
	}

	setStatus(t, node, "worker", protocol.StatusIdle)

	select {
	case messages := <-received:
		if len(messages) != 1 || messages[0].Text != sent.Text {
			t.Fatalf("messages = %+v", messages)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the message was not delivered")
	}
}

func setStatus(t *testing.T, node *client.Client, id string, status protocol.Status) {
	t.Helper()
	if err := node.Register(t.Context(), protocol.Session{ID: id, Status: status}); err != nil {
		t.Fatal(err)
	}
}

func TestAWaitEndsQuietlyWhenItIsNoLongerNeeded(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, node *client.Client){
		"another wait replaced it": func(t *testing.T, node *client.Client) {
			ctx, stop := context.WithCancel(t.Context())
			t.Cleanup(stop)
			go node.Receive(ctx, "worker", true)
		},
		"the session ended": func(t *testing.T, node *client.Client) {
			if err := node.End(t.Context(), "worker"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			served := newNode(t, "laptop")
			node := connect(t, served.LocalHandler())
			register(t, node, "worker", "issue-12")
			ended := make(chan error, 1)
			go func() {
				messages, err := node.Receive(t.Context(), "worker", true)
				if len(messages) > 0 {
					err = errors.New("it received a message")
				}
				ended <- err
			}()
			waitUntilWaiting(t, served, "worker", 1)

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

func waitUntilWaiting(t *testing.T, node *Node, id string, waiters int) {
	t.Helper()
	for range 500 {
		node.mutex.Lock()
		waiting := node.waiters[id]
		node.mutex.Unlock()
		if waiting == waiters {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no hook is waiting")
}

func TestAMessageStaysWhenTheWaitingHookIsGone(t *testing.T) {
	served := newNode(t, "laptop")
	node := connect(t, served.LocalHandler())
	register(t, node, "worker", "issue-12")
	waiting, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() {
		served.receive(waiting, "worker", true)
		close(ended)
	}()
	waitUntilWaiting(t, served, "worker", 1)
	stop()
	<-ended

	send(t, node, protocol.Message{Target: "worker", Text: "Dates are in UTC."})

	if messages := receive(t, node, "worker"); len(messages) != 1 {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestTheSessionThatEditedABranchLastHoldsItsClaim(t *testing.T) {
	node := connect(t, newNode(t, "laptop").LocalHandler())
	register(t, node, "first", "main")
	register(t, node, "second", "main")
	contested := protocol.Claim{Repository: "acme/storefront", Branch: "issue-12"}
	kept := protocol.Claim{Repository: "acme/billing", Branch: "issue-12"}

	for _, request := range []protocol.ClaimRequest{
		{Session: "first", Claim: kept}, {Session: "first", Claim: contested}, {Session: "second", Claim: contested},
	} {
		if err := node.Claim(t.Context(), request.Session, request.Claim); err != nil {
			t.Fatal(err)
		}
	}

	sessions, err := node.Sessions(t.Context())
	if err != nil || !slices.Equal(sessions[0].Claims, []protocol.Claim{kept}) || !slices.Equal(sessions[1].Claims, []protocol.Claim{contested}) {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
}

func TestMaintainForgetsEndedProcessesAndOldMessages(t *testing.T) {
	node := newNode(t, "laptop")
	for _, session := range []protocol.Session{
		{ID: "running", ProcessID: 7, ProcessName: "claude"},
		{ID: "ended", ProcessID: 8, ProcessName: "claude"},
		{ID: "replaced by another program", ProcessID: 7, ProcessName: "codex"},
	} {
		if err := node.register(session); err != nil {
			t.Fatal(err)
		}
	}
	if err := node.accept(protocol.Message{ID: "old1", Target: "running", SentAt: time.Now().Add(-messageLifetime - time.Minute)}); err != nil {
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
	before, err := New("laptop", directory)
	if err != nil {
		t.Fatal(err)
	}
	send(t, connect(t, before.LocalHandler()), protocol.Message{Target: "issue-12", Text: "Dates are in UTC."})

	after, err := New("laptop", directory)

	if err != nil || len(after.state.Pending) != 1 {
		t.Fatalf("%v", err)
	}
}

func TestAnAnswerToSomeoneOutsideASessionBecomesTheSessionsLastReply(t *testing.T) {
	node := connect(t, newNode(t, "laptop").LocalHandler())
	register(t, node, "worker", "issue-12")
	send(t, node, protocol.Message{Target: "worker", Text: "Which time zone?"})
	question := receive(t, node, "worker")[0]

	err := node.Reply(t.Context(), protocol.ReplyRequest{Message: question.ID, From: protocol.Sender{Session: "worker"}, Text: "UTC."})

	sessions, listError := node.Sessions(t.Context())
	if err != nil || listError != nil || sessions[0].LastReply == nil || !strings.Contains(sessions[0].LastReply.Text, "UTC") {
		t.Fatalf("%v, %v, %+v", err, listError, sessions)
	}
}

func TestTheTextOfASessionsRepliesStaysOnItsDevice(t *testing.T) {
	const reply = "The customer list is in the export."
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	transcript := filepath.Join(t.TempDir(), "transcript.jsonl")
	line := `{"type":"assistant","timestamp":"2026-12-29T09:00:00Z","message":{"content":"` + reply + `"}}` + "\n"
	if err := os.WriteFile(transcript, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := desktop.Register(t.Context(), protocol.Session{ID: "worker", Agent: "claude", TranscriptFile: transcript}); err != nil {
		t.Fatal(err)
	}

	maintain(t, laptopNode)

	own, ownError := desktop.Sessions(t.Context())
	seen, seenError := laptop.Sessions(t.Context())
	if ownError != nil || len(own) != 1 || own[0].LastReply == nil || own[0].LastReply.Text != reply {
		t.Fatalf("on its device = %+v, %v", own, ownError)
	}
	if seenError != nil || len(seen) != 1 || seen[0].LastReply != nil || seen[0].TranscriptFile != "" {
		t.Fatalf("on another device = %+v, %v", seen, seenError)
	}
}

func TestAMailboxKeepsTheAnswersToItsMessages(t *testing.T) {
	const mailbox = "@opr"
	node := connect(t, newNode(t, "laptop").LocalHandler())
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

func TestAProgramAnswersAMessageInItsMailbox(t *testing.T) {
	const mailbox = "@opr"
	node := connect(t, newNode(t, "laptop").LocalHandler())
	register(t, node, "worker", "issue-12")
	send(t, node, protocol.Message{Target: mailbox, From: protocol.Sender{Session: "worker"}, Text: "May I rebase?"})
	question := inbox(t, node, mailbox)[0]

	err := node.Reply(t.Context(), protocol.ReplyRequest{Message: question.ID, From: protocol.Sender{Mailbox: mailbox}, Text: "Yes."})

	if answers := receive(t, node, "worker"); err != nil || len(answers) != 1 || answers[0].InReplyTo != question.ID {
		t.Fatalf("%v, answers = %+v", err, answers)
	}
}

func TestAnOlderNodeMakesWayForTheOneOfANewerCommand(t *testing.T) {
	older, newer := newNode(t, "laptop"), newNode(t, "laptop")
	built := time.Now()
	serve := func(node *Node, started time.Time, stop func()) *httptest.Server {
		server := httptest.NewServer(node.makeWayForNewer(started, stop, node.LocalHandler()))
		t.Cleanup(server.Close)
		return server
	}
	var current atomic.Pointer[httptest.Server]
	newerServer := serve(newer, built, func() { t.Error("the newer node stopped") })
	current.Store(serve(older, built.Add(-time.Hour), func() { current.Store(newerServer) }))
	command := client.New(func(context.Context) (net.Conn, error) {
		return net.Dial("tcp", current.Load().Listener.Addr().String())
	})
	command.Built = built

	register(t, command, "one", "issue-12")

	if len(older.ownSessions()) != 0 || len(newer.ownSessions()) != 1 {
		t.Fatalf("the older node has %+v and the newer %+v", older.ownSessions(), newer.ownSessions())
	}
}

func TestAMessageReachesAMailboxOnTheDeviceItNames(t *testing.T) {
	fabric := newFabric()
	_, laptop := fabric.add(t, "Laptop.local")
	_, cloud := fabric.add(t, "cloud")
	joinDevices(t, laptop, cloud)

	send(t, cloud, protocol.Message{Target: "@opr@laptop", Text: "Dates are in UTC."})
	_, unknown := cloud.Send(t.Context(), protocol.Message{Target: "@opr@desktop", Text: "Dates are in UTC."})

	there, err := laptop.Inbox(t.Context(), "@opr")
	if err != nil || len(there) != 1 || there[0].From.Device != "cloud" {
		t.Fatalf("the laptop's mailbox has %+v, %v", there, err)
	}
	if here, err := cloud.Inbox(t.Context(), "@opr"); err != nil || len(here) != 0 {
		t.Fatalf("the sender's own mailbox has %+v, %v", here, err)
	}
	if unknown == nil {
		t.Fatal("a device that is not paired was accepted")
	}
}

func TestAMailboxIsOpenOnEveryDeviceWhileAProgramReadsIt(t *testing.T) {
	const mailbox = "@opr"
	fabric := newFabric()
	laptop, laptopClient := fabric.add(t, "laptop")
	desktop, desktopClient := fabric.add(t, "desktop")
	joinDevices(t, laptopClient, desktopClient)
	mailboxes := func() [2][]string {
		maintain(t, laptop, desktop)
		here, err := laptopClient.Mailboxes(t.Context())
		there, otherError := desktopClient.Mailboxes(t.Context())
		if err != nil || otherError != nil {
			t.Fatal(err, otherError)
		}
		return [2][]string{here, there}
	}
	if _, err := laptopClient.Inbox(t.Context(), mailbox); err != nil {
		t.Fatal(err)
	}

	whileRead := mailboxes()
	laptop.now = func() time.Time { return time.Now().Add(mailboxOpenTime) }
	afterwards := mailboxes()

	if !slices.Equal(whileRead[0], []string{mailbox}) || !slices.Equal(whileRead[1], []string{mailbox + "@laptop"}) {
		t.Fatalf("while read: %q", whileRead)
	}
	if len(afterwards[0]) != 0 || len(afterwards[1]) != 0 {
		t.Fatalf("afterwards: %q", afterwards)
	}
}

func TestASessionThatStartsAgainWhileNoMailboxIsOpenHearsOfTheNextOne(t *testing.T) {
	const mailbox, session = "@opr", "one"
	laptop, laptopClient := newFabric().add(t, "laptop")
	untold := func(start bool) []string {
		mailboxes, err := laptopClient.UntoldMailboxes(t.Context(), session, start)
		if err != nil {
			t.Fatal(err)
		}
		return mailboxes
	}
	open := func() {
		if _, err := laptopClient.Inbox(t.Context(), mailbox); err != nil {
			t.Fatal(err)
		}
	}
	open()
	untold(true)
	laptop.now = func() time.Time { return time.Now().Add(mailboxOpenTime) }
	untold(true)

	open()

	if told := untold(false); !slices.Equal(told, []string{mailbox}) {
		t.Fatalf("told of %q", told)
	}
}

func inviteReusably(t *testing.T, node *client.Client) (code string) {
	t.Helper()
	if err := node.SetRelay(t.Context(), "https://relay.example.com"); err != nil {
		t.Fatal(err)
	}
	invitation, err := node.Invite(t.Context(), protocol.InviteRequest{Reusable: true})
	if err != nil {
		t.Fatal(err)
	}
	return invitation.Code
}

func deviceNames(node *Node) []string {
	names := []string{}
	for _, device := range node.devices() {
		names = append(names, device.Name)
	}
	return names
}

func TestMachinesWithTheReusableCodeJoinByThemselvesUntilItIsRevoked(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	code := inviteReusably(t, laptop)
	cloud := func(name string) *Node {
		node, _ := fabric.add(t, name)
		node.standingCode = code
		return node
	}

	maintain(t, cloud("cloud-a"), cloud("cloud-b"))
	joined := deviceNames(laptopNode)
	if err := laptop.Revoke(t.Context()); err != nil {
		t.Fatal(err)
	}
	maintain(t, cloud("cloud-c"))
	left := deviceNames(laptopNode)

	if !slices.Equal(joined, []string{"desktop", nameAfterJoining("cloud-a"), nameAfterJoining("cloud-b")}) || !slices.Equal(left, []string{"desktop"}) {
		t.Fatalf("joined = %q, left after revoking = %q", joined, left)
	}
}

func TestAMachineKeepsTryingToJoinUntilTheOtherDeviceIsAwake(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	cloudNode, _ := fabric.add(t, "cloud")
	cloudNode.standingCode = inviteReusably(t, laptop)
	fabric.reachable.Store(false)
	maintain(t, cloudNode)
	fabric.reachable.Store(true)

	cloudNode.now = func() time.Time { return time.Now().Add(joinRetryInterval) }
	maintain(t, cloudNode)

	if names := deviceNames(laptopNode); !slices.Equal(names, []string{nameAfterJoining("cloud")}) {
		t.Fatalf("devices = %q", names)
	}
}

func TestOnlyADeviceThatJoinedWithTheReusableCodeIsForgottenWhenItStaysAway(t *testing.T) {
	fabric := newFabric()
	laptopNode, laptop := fabric.add(t, "laptop")
	_, desktop := fabric.add(t, "desktop")
	joinDevices(t, laptop, desktop)
	code := inviteReusably(t, laptop)
	cloudNode, _ := fabric.add(t, "cloud")
	cloudNode.standingCode = code
	if _, err := desktop.Join(t.Context(), code); err != nil {
		t.Fatal(err)
	}
	maintain(t, cloudNode)

	laptopNode.now = func() time.Time { return time.Now().Add(messageLifetime - time.Hour) }
	maintain(t, laptopNode)
	before := deviceNames(laptopNode)
	laptopNode.now = func() time.Time { return time.Now().Add(messageLifetime + time.Hour) }
	maintain(t, laptopNode)
	after := deviceNames(laptopNode)

	slices.Sort(before)
	if !slices.Equal(before, []string{nameAfterJoining("cloud"), "desktop"}) || !slices.Equal(after, []string{"desktop"}) {
		t.Fatalf("before = %q, after = %q", before, after)
	}
}

func TestTwoDevicesConnectThroughTheRealConnector(t *testing.T) {
	if _, err := findLinkProgram(); err != nil {
		t.Skip(err)
	}
	start := func(name string) (*Node, *client.Client) {
		directory, err := os.MkdirTemp("", "node")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(directory) })
		node, err := New(name, directory)
		if err != nil {
			t.Fatal(err)
		}
		peers, err := node.servePeers(directory)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			peers.Close()
			node.network.Stop()
		})
		return node, connect(t, node.LocalHandler())
	}
	laptopNode, laptop := start("laptop")
	_, desktop := start("desktop")
	joinDevices(t, laptop, desktop)
	register(t, desktop, "worker", "issue-12-api")
	maintain(t, laptopNode)

	send(t, laptop, protocol.Message{Target: "issue-12", Text: "Dates are in UTC."})

	if messages := receive(t, desktop, "worker"); len(messages) != 1 || messages[0].From.Device != "laptop" {
		t.Fatalf("messages = %+v", messages)
	}
}
