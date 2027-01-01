package node

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ghmeier/agent-session/internal/claudecode"
	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/codex"
	"github.com/ghmeier/agent-session/internal/enrollment"
	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
	"github.com/ghmeier/agent-session/internal/transcript"
)

const (
	messageLifetime = 7 * 24 * time.Hour
	peerTimeout     = 3 * time.Second
	mailboxOpenTime = time.Minute

	descriptionLimit = 200
	claimLimit       = 20
)

type state struct {
	Grants    []enrollment.Grant `json:"grants,omitempty"`
	Events    []protocol.Event   `json:"events,omitempty"`
	Devices   []Device           `json:"devices,omitempty"`
	Relay     string             `json:"relay,omitempty"`
	Reusable  string             `json:"reusable_secret,omitempty"`
	Removed   []string           `json:"removed_devices,omitempty"`
	Sessions  []protocol.Session `json:"sessions"`
	Pending   []protocol.Message `json:"pending"`
	Delivered []protocol.Message `json:"delivered"`
}

type Node struct {
	device  string
	path    string
	network network
	running func() (process.Table, error)
	now     func() time.Time

	ticket       *enrollment.Ticket
	standingCode string
	problem      string
	lastJoinTry  time.Time
	lastRefusal  time.Time
	retrySave    bool

	lastRequest atomic.Int64
	joining     atomic.Int64
	connecting  sync.Mutex

	mutex       sync.Mutex
	state       state
	id          string
	remote      map[string]protocol.DeviceStatus
	sharedNames map[string]string
	toPassOn    chan struct{}
	inboxReads  map[string]time.Time
	told        map[string]bool
	invitations []invitation
	waiters     map[string]int
	changed     chan struct{}
	transcripts transcript.Reader
	asked       []*askedQuestions
}

func New(device, directory string) (*Node, error) {
	node := &Node{
		device: device, path: filepath.Join(directory, "state.json"), network: &link{directory: directory},
		remote: map[string]protocol.DeviceStatus{}, sharedNames: map[string]string{}, toPassOn: make(chan struct{}, 1), inboxReads: map[string]time.Time{}, told: map[string]bool{},
		running: process.Running, now: time.Now, waiters: map[string]int{}, changed: make(chan struct{}),
	}
	ticket, err := readTicket(directory)
	if err != nil {
		return nil, err
	}
	node.ticket = ticket
	if ticket != nil {
		node.state.Relay = ticket.Relay
	}
	content, err := os.ReadFile(node.path)
	if errors.Is(err, fs.ErrNotExist) {
		return node, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(content, &node.state); err != nil {
		return nil, fmt.Errorf("reading %s: %w", node.path, err)
	}
	return node, nil
}

func (node *Node) change(apply func(state *state) error) error {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	if err := apply(&node.state); err != nil {
		return err
	}
	node.announceChange()
	return node.save()
}

func (node *Node) announceChange() {
	close(node.changed)
	node.changed = make(chan struct{})
}

func (node *Node) save() (err error) {
	// If a disk write fails, keep denials in force and retry even when the
	// next synchronization brings no new records.
	defer func() { node.retrySave = err != nil }()
	content, err := json.Marshal(node.state)
	if err != nil {
		return err
	}
	temporary := node.path + ".writing"
	if err := os.WriteFile(temporary, content, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, node.path)
}

func (state *state) session(id string) *protocol.Session {
	for index := range state.Sessions {
		if state.Sessions[index].ID == id {
			return &state.Sessions[index]
		}
	}
	return nil
}

func (state *state) has(id string) bool {
	return slices.ContainsFunc(slices.Concat(state.Pending, state.Delivered), func(message protocol.Message) bool { return message.ID == id })
}

func (node *Node) register(session protocol.Session) error {
	if session.ID == "" {
		return errors.New("a session needs an id")
	}
	return node.change(func(state *state) error {
		session.Device, session.LastActive = node.device, node.now()
		if session.Status == protocol.StatusIdle {
			node.withdrawQuestions(session.ID)
		}
		if known := state.session(session.ID); known != nil {
			session.LastReply, session.Claims = known.LastReply, known.Claims
			session.TranscriptFile = cmp.Or(session.TranscriptFile, known.TranscriptFile)
			session.Mentions = session.Mentions.After(known.Mentions)
			*known = session
			return nil
		}
		state.Sessions = append(state.Sessions, session)
		return nil
	})
}

func (node *Node) claim(request protocol.ClaimRequest) error {
	node.mutex.Lock()
	session := node.state.session(request.Session)
	recorded := session == nil || len(session.Claims) > 0 && session.Claims[0] == request.Claim
	node.mutex.Unlock()
	if recorded {
		return nil
	}
	return node.change(func(state *state) error {
		session := state.session(request.Session)
		if session == nil {
			return nil
		}
		for index := range state.Sessions {
			holder := &state.Sessions[index]
			if slices.Contains(holder.Claims, request.Claim) {
				holder.Claims = slices.DeleteFunc(slices.Clone(holder.Claims), func(claim protocol.Claim) bool { return claim == request.Claim })
			}
		}
		claims := slices.Insert(session.Claims, 0, request.Claim)
		session.Claims = claims[:min(len(claims), claimLimit)]
		return nil
	})
}

func (node *Node) end(id string) error {
	return node.change(func(state *state) error {
		state.Sessions = slices.DeleteFunc(state.Sessions, func(session protocol.Session) bool { return session.ID == id })
		delete(node.told, id)
		node.withdrawQuestions(id)
		return nil
	})
}

func (node *Node) ownSessions() []protocol.Session {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	return slices.Clone(node.state.Sessions)
}

func (node *Node) sessions() []protocol.Session {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	return node.knownSessions()
}

func (node *Node) knownSessions() []protocol.Session {
	sessions := slices.Clone(node.state.Sessions)
	for _, device := range node.state.Devices {
		if !device.expired(node.now()) {
			sessions = append(sessions, node.remote[device.ID].Sessions...)
		}
	}
	for _, device := range node.sharedDevices() {
		sessions = append(sessions, device.Sessions...)
	}
	return sessions
}

func described(sessions []protocol.Session) []protocol.Session {
	sessions = slices.Clone(sessions)
	for index, session := range sessions {
		switch {
		case session.DeviceID != "":
		case session.Agent == "claude":
			sessions[index] = claudecode.Describe(session)
		case session.Agent == "codex":
			sessions[index] = codex.Describe(session)
		}
	}
	return sessions
}

func (node *Node) nameOf(id string) (name string, paired bool) {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	if device := node.active(id); device != nil {
		return device.Name, true
	}
	return "", false
}

func (node *Node) send(ctx context.Context, message protocol.Message) (protocol.SendResult, error) {
	message.Destination = protocol.Membership{}
	return node.sendTo(ctx, message)
}

func (node *Node) sendTo(ctx context.Context, message protocol.Message) (protocol.SendResult, error) {
	message.Target, message.Text = strings.TrimSpace(message.Target), strings.TrimSpace(message.Text)
	if message.Target == "" || message.Text == "" {
		return protocol.SendResult{}, errors.New("a message needs a target and a text")
	}
	if protocol.IsMailbox(message.Target) && message.DeviceID == "" {
		var err error
		if message.Target, message.DeviceID, err = node.locateMailbox(message.Target); err != nil {
			return protocol.SendResult{}, err
		}
	}
	message.From.Device, message.From.DeviceID, message.From.Through, message.From.ThroughID = "", "", "", ""
	message.From.Membership = protocol.Membership{}
	message.ID, message.SentAt = strings.ToLower(rand.Text()[:12]), node.now()
	if err := node.accept(message); err != nil {
		return protocol.SendResult{}, err
	}
	recipient, found := node.recipient(message)
	node.forward(ctx)
	if !found {
		return protocol.SendResult{}, nil
	}
	return protocol.SendResult{Recipient: &recipient}, nil
}

func (node *Node) locateMailbox(target string) (mailbox, deviceID string, err error) {
	name, device, elsewhere := strings.Cut(target[1:], "@")
	mailbox = "@" + name
	if !elsewhere || sameDevice(device, node.name()) {
		return mailbox, "", nil
	}
	for _, paired := range node.devices() {
		if !paired.expired(node.now()) && sameDevice(device, paired.Name) {
			return mailbox, paired.ID, nil
		}
	}
	node.mutex.Lock()
	defer node.mutex.Unlock()
	for _, shared := range node.sharedDevices() {
		if sameDevice(device, shared.Name) {
			return mailbox, shared.ID, nil
		}
	}
	return "", "", fmt.Errorf("no paired device is named %q; ase device lists them", device)
}

func sameDevice(written, name string) bool {
	return strings.EqualFold(written, name) || strings.EqualFold(written, strings.TrimSuffix(name, ".local"))
}

func (node *Node) recipient(message protocol.Message) (protocol.Session, bool) {
	if message.DeviceID != "" {
		name, known := node.nameOf(message.DeviceID)
		if !known {
			name, known = node.sharedNameOf(message.DeviceID)
		}
		return protocol.Session{ID: message.Target, Device: name, DeviceID: message.DeviceID}, known
	}
	return message.Recipient(node.sessions())
}

var messageID = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

func (node *Node) senderActive(from protocol.Sender) bool {
	return node.permits(from.Membership) && node.active(cmp.Or(from.ThroughID, from.DeviceID)) != nil
}

func (node *Node) accept(message protocol.Message) error {
	if !messageID.MatchString(message.ID) || message.InReplyTo != "" && !messageID.MatchString(message.InReplyTo) {
		return errors.New("a message needs an id of lowercase letters and digits")
	}
	message.From.Description = oneLine(message.From.Description, descriptionLimit)
	return node.change(func(state *state) error {
		if message.From.DeviceID != "" {
			peer := node.active(cmp.Or(message.From.ThroughID, message.From.DeviceID))
			if peer == nil || (message.DeviceID != "" && node.active(message.DeviceID) == nil) {
				return errNotPaired
			}
			if message.From.ThroughID == "" {
				// Direct senders cannot choose their own credential or deadline.
				message.From.Membership = peer.membership()
			} else if !node.permits(message.From.Membership) {
				return errNotPaired
			}
		}
		if !node.permits(message.Destination) {
			return errNotPaired
		}
		if !state.has(message.ID) {
			state.Pending = append(state.Pending, message)
		}
		return nil
	})
}

func (node *Node) forward(ctx context.Context) {
	node.mutex.Lock()
	pending := slices.Clone(node.state.Pending)
	node.mutex.Unlock()
	failed := map[string]bool{}
	for _, message := range pending {
		destination := message.DeviceID
		if destination == "" && message.From.DeviceID == "" {
			recipient, _ := node.recipient(message)
			destination = recipient.DeviceID
		}
		if destination == "" {
			continue
		}
		// A lost answer may mean the message was accepted. Retry the same ID
		// and destination through another hub so the receiver can deduplicate.
		tried := map[string]bool{}
		for ctx.Err() == nil {
			device, chosen := node.chooseDevice(message.ID, destination, tried)
			if !chosen {
				break
			}
			tried[device.ID] = true
			if failed[device.ID] {
				continue
			}
			message.Destination = protocol.Membership{}
			message.DeviceID, message.ThroughID = "", ""
			if device.ID != destination {
				message.DeviceID = destination
			}
			sending, cancel := context.WithTimeout(ctx, peerTimeout)
			_, err := node.peer(device).Send(sending, message)
			cancel()
			if err != nil {
				if _, unreachable := errors.AsType[client.ConnectionError](err); !unreachable {
					// Respect a refusal. Wait for normal synchronization instead
					// of trying another hub with possibly stale permissions.
					break
				}
				failed[device.ID] = true
				continue
			}
			node.change(func(state *state) error {
				state.Pending = withoutMessage(state.Pending, message.ID)
				return nil
			})
			break
		}
	}
}

func (node *Node) chooseDevice(message, destination string, tried map[string]bool) (chosen Device, found bool) {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	index := slices.IndexFunc(node.state.Pending, func(pending protocol.Message) bool { return pending.ID == message })
	if index < 0 {
		return Device{}, false
	}
	pending := &node.state.Pending[index]
	if pending.DeviceID != "" && pending.DeviceID != destination {
		// A concurrent forward already pinned this message.
		return Device{}, false
	}
	if pending.From.DeviceID != "" && !node.senderActive(pending.From) {
		return Device{}, false
	}
	membership := pending.Destination
	if !node.permits(membership) {
		return Device{}, false
	}
	device, through := node.active(destination), ""
	if device == nil && pending.From.DeviceID == "" {
		var advertised protocol.Membership
		device, advertised = node.sharedRoute(destination, pending.ThroughID, tried)
		if device != nil {
			through = device.ID
			if membership.Enrollment == "" {
				membership = advertised
			}
			if !node.permits(advertised) || (advertised.Enrollment != "" && membership.Enrollment != advertised.Enrollment) {
				return Device{}, false
			}
		}
	}
	if device == nil || tried[device.ID] {
		return Device{}, false
	}
	if pending.DeviceID != destination || pending.ThroughID != through || pending.Destination != membership {
		pending.Destination = membership
		pending.DeviceID, pending.ThroughID = destination, through
		if node.save() != nil {
			return Device{}, false
		}
	}
	return *device, true
}

func (node *Node) waitsForDevice() bool {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	return slices.ContainsFunc(node.state.Pending, func(message protocol.Message) bool { return message.DeviceID != "" })
}

func withoutMessage(messages []protocol.Message, id string) []protocol.Message {
	return slices.DeleteFunc(messages, func(message protocol.Message) bool { return message.ID == id })
}

func (node *Node) receive(ctx context.Context, id string, wait bool) ([]protocol.Message, error) {
	waiter := 0
	if wait {
		node.mutex.Lock()
		node.waiters[id]++
		waiter = node.waiters[id]
		node.announceChange()
		node.mutex.Unlock()
	}
	for {
		messages, changed, err := node.take(ctx, id, waiter)
		if err != nil || changed == nil {
			return messages, err
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (node *Node) take(ctx context.Context, id string, waiter int) ([]protocol.Message, <-chan struct{}, error) {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	session := node.state.session(id)
	if session == nil {
		if waiter > 0 {
			return nil, nil, nil
		}
		return nil, nil, errUnknownSession(id)
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if waiter > 0 && node.waiters[id] != waiter {
		return nil, nil, nil
	}
	if waiter > 0 && session.Status != protocol.StatusIdle {
		return nil, node.changed, nil
	}
	var taken []protocol.Message
	known := node.knownSessions()
	for _, message := range node.state.Pending {
		candidates := known
		if message.From.DeviceID != "" {
			if !node.senderActive(message.From) {
				continue
			}
			candidates = node.state.Sessions
		}
		if recipient, found := message.Recipient(candidates); message.DeviceID == "" && found && recipient.ID == id {
			taken = append(taken, message)
		}
	}
	if len(taken) == 0 {
		if waiter > 0 {
			return nil, node.changed, nil
		}
		return nil, nil, nil
	}
	for _, message := range taken {
		node.state.Pending = withoutMessage(node.state.Pending, message.ID)
	}
	node.state.Delivered = append(node.state.Delivered, taken...)
	session.Status, session.LastActive = protocol.StatusBusy, node.now()
	return taken, nil, node.save()
}

func (node *Node) ownMailboxes() []string {
	var open []string
	for mailbox, readAt := range node.inboxReads {
		if node.now().Sub(readAt) < mailboxOpenTime {
			open = append(open, mailbox)
		}
	}
	slices.Sort(open)
	return open
}

func (node *Node) openMailboxes() []string {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	open := node.ownMailboxes()
	for _, device := range node.state.Devices {
		if device.expired(node.now()) {
			continue
		}
		for _, mailbox := range node.remote[device.ID].Mailboxes {
			open = append(open, mailbox+"@"+device.Name)
		}
	}
	for _, device := range node.sharedDevices() {
		for _, mailbox := range device.Mailboxes {
			open = append(open, mailbox+"@"+device.Name)
		}
	}
	return open
}

func (node *Node) mailboxes(request protocol.MailboxesRequest) []string {
	open := node.openMailboxes()
	if request.Session == "" {
		return open
	}
	node.mutex.Lock()
	defer node.mutex.Unlock()
	if node.told[request.Session] && !request.Start {
		return nil
	}
	if len(open) == 0 {
		delete(node.told, request.Session)
	} else {
		node.told[request.Session] = true
	}
	return open
}

func (node *Node) inbox(mailbox string) []protocol.Message {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	node.inboxReads[mailbox] = node.now()
	messages := []protocol.Message{}
	for _, message := range node.state.Pending {
		if message.From.DeviceID != "" && !node.senderActive(message.From) {
			continue
		}
		if message.Target == mailbox && message.DeviceID == "" {
			messages = append(messages, message)
		}
	}
	return messages
}

func (node *Node) reply(ctx context.Context, reply protocol.ReplyRequest) error {
	node.mutex.Lock()
	inMailboxes := slices.DeleteFunc(slices.Clone(node.state.Pending), func(message protocol.Message) bool {
		return !protocol.IsMailbox(message.Target) || message.DeviceID != ""
	})
	readable := slices.Concat(node.state.Delivered, inMailboxes)
	index := slices.IndexFunc(readable, func(message protocol.Message) bool { return message.ID == reply.Message })
	if index < 0 {
		node.mutex.Unlock()
		return fmt.Errorf("no delivered message has the id %s", reply.Message)
	}
	original := readable[index]
	node.mutex.Unlock()
	if !node.canAnswer(original.From) {
		return errNotPaired
	}
	if target := cmp.Or(original.From.Mailbox, original.From.Session); target != "" {
		_, err := node.sendTo(ctx, protocol.Message{
			Target: target, DeviceID: original.From.DeviceID, ThroughID: original.From.ThroughID,
			Destination: original.From.Membership, From: reply.From, InReplyTo: original.ID, Text: reply.Text,
		})
		return err
	}
	return node.change(func(state *state) error {
		session := state.session(reply.From.Session)
		if session == nil {
			return errors.New("only an agent session can answer a message that came from outside one")
		}
		session.LastReply = &protocol.Reply{Text: reply.Text, At: node.now()}
		return nil
	})
}

func (node *Node) maintain(ctx context.Context) (sessions int, err error) {
	table, tableError := node.running()
	expired := func(message protocol.Message) bool {
		return !node.permits(message.From.Membership) || !node.permits(message.Destination) || node.now().Sub(message.SentAt) > messageLifetime
	}
	ended := func(session protocol.Session) bool {
		return tableError == nil && session.ProcessID != 0 && table[session.ProcessID].Name != session.ProcessName
	}
	node.mutex.Lock()
	stale := node.retrySave || slices.ContainsFunc(node.state.Sessions, ended) ||
		slices.ContainsFunc(node.state.Pending, expired) || slices.ContainsFunc(node.state.Delivered, expired)
	node.mutex.Unlock()
	if stale {
		err = node.change(func(state *state) error {
			state.Sessions = slices.DeleteFunc(state.Sessions, ended)
			state.Pending = slices.DeleteFunc(state.Pending, expired)
			state.Delivered = slices.DeleteFunc(state.Delivered, expired)
			return nil
		})
	}
	node.expireMemberships()
	node.forgetTemporaryDevices()
	if node.ticket != nil {
		node.joinHubs(ctx)
	} else {
		node.joinStandingDevice(ctx)
	}
	node.refreshDevices(ctx)
	node.forward(ctx)
	return len(node.ownSessions()), err
}

func errUnknownSession(id string) error { return fmt.Errorf("no session here has the id %s", id) }
