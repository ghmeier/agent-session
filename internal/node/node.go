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

	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

const (
	messageLifetime = 7 * 24 * time.Hour
	peerTimeout     = 3 * time.Second
	mailboxOpenTime = time.Minute

	descriptionLimit = 200
)

type state struct {
	Devices   []Device           `json:"devices,omitempty"`
	Relay     string             `json:"relay,omitempty"`
	Reusable  string             `json:"reusable_secret,omitempty"`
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

	standingCode string
	lastJoinTry  time.Time

	lastRequest atomic.Int64
	joining     atomic.Int64
	connecting  sync.Mutex

	mutex       sync.Mutex
	state       state
	remote      map[string]protocol.DeviceStatus
	inboxReads  map[string]time.Time
	invitations []invitation
	waiters     map[string]int
	changed     chan struct{}
}

func New(device, directory string) (*Node, error) {
	node := &Node{
		device: device, path: filepath.Join(directory, "state.json"), network: &link{directory: directory},
		remote: map[string]protocol.DeviceStatus{}, inboxReads: map[string]time.Time{},
		running: process.Running, now: time.Now, waiters: map[string]int{}, changed: make(chan struct{}),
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
	close(node.changed)
	node.changed = make(chan struct{})
	return node.save()
}

func (node *Node) save() error {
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
		if known := state.session(session.ID); known != nil {
			session.LastReply = known.LastReply
			session.Mentions = session.Mentions.After(known.Mentions)
			*known = session
			return nil
		}
		state.Sessions = append(state.Sessions, session)
		return nil
	})
}

func (node *Node) setStatus(id string, status protocol.Status) error {
	return node.change(func(state *state) error {
		session := state.session(id)
		if session == nil {
			return errUnknownSession(id)
		}
		session.Status, session.LastActive = status, node.now()
		return nil
	})
}

func (node *Node) end(id string) error {
	return node.change(func(state *state) error {
		state.Sessions = slices.DeleteFunc(state.Sessions, func(session protocol.Session) bool { return session.ID == id })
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
		sessions = append(sessions, node.remote[device.ID].Sessions...)
	}
	return sessions
}

func (node *Node) nameOf(id string) (name string, paired bool) {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	if device := node.state.device(withID(id)); device != nil {
		return device.Name, true
	}
	return "", false
}

func (node *Node) send(ctx context.Context, message protocol.Message) (protocol.SendResult, error) {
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
	if !elsewhere || sameDevice(device, node.device) {
		return mailbox, "", nil
	}
	for _, paired := range node.devices() {
		if sameDevice(device, paired.Name) {
			return mailbox, paired.ID, nil
		}
	}
	return "", "", fmt.Errorf("no paired device is named %q; ase device lists them", device)
}

func sameDevice(written, name string) bool {
	return strings.EqualFold(written, name) || strings.EqualFold(written, strings.TrimSuffix(name, ".local"))
}

func (node *Node) recipient(message protocol.Message) (protocol.Session, bool) {
	if message.DeviceID != "" {
		name, paired := node.nameOf(message.DeviceID)
		return protocol.Session{ID: message.Target, Device: name, DeviceID: message.DeviceID}, paired
	}
	return message.Recipient(node.sessions())
}

var messageID = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

func (node *Node) accept(message protocol.Message) error {
	if !messageID.MatchString(message.ID) || message.InReplyTo != "" && !messageID.MatchString(message.InReplyTo) {
		return errors.New("a message needs an id of lowercase letters and digits")
	}
	message.From.Description = oneLine(message.From.Description, descriptionLimit)
	return node.change(func(state *state) error {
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
		if message.From.DeviceID != "" {
			continue
		}
		recipient, found := node.recipient(message)
		if !found || recipient.DeviceID == "" || failed[recipient.DeviceID] {
			continue
		}
		// A lost answer leaves open whether the device has the message, so no other device or session may get it.
		device, chosen := node.chooseDevice(message.ID, recipient.DeviceID)
		if !chosen {
			continue
		}
		message.DeviceID = ""
		sending, cancel := context.WithTimeout(ctx, peerTimeout)
		_, err := node.peer(device).Send(sending, message)
		cancel()
		if err != nil {
			failed[device.ID] = true
			continue
		}
		node.change(func(state *state) error {
			state.Pending = withoutMessage(state.Pending, message.ID)
			return nil
		})
	}
}

func (node *Node) chooseDevice(message, id string) (chosen Device, found bool) {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	device := node.state.device(withID(id))
	index := slices.IndexFunc(node.state.Pending, func(pending protocol.Message) bool { return pending.ID == message })
	if device == nil || index < 0 {
		return Device{}, false
	}
	if node.state.Pending[index].DeviceID != id {
		node.state.Pending[index].DeviceID = id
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
		node.mutex.Unlock()
		if err := node.setStatus(id, protocol.StatusIdle); err != nil {
			return nil, err
		}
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
	if waiter > 0 && (node.waiters[id] != waiter || session.Status != protocol.StatusIdle) {
		return nil, nil, nil
	}
	var taken []protocol.Message
	known := node.knownSessions()
	for _, message := range node.state.Pending {
		candidates := known
		if message.From.DeviceID != "" {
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
		for _, mailbox := range node.remote[device.ID].Mailboxes {
			open = append(open, mailbox+"@"+device.Name)
		}
	}
	return open
}

func (node *Node) inbox(mailbox string) []protocol.Message {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	node.inboxReads[mailbox] = node.now()
	messages := []protocol.Message{}
	for _, message := range node.state.Pending {
		if message.Target == mailbox && message.DeviceID == "" {
			messages = append(messages, message)
		}
	}
	return messages
}

func (node *Node) reply(ctx context.Context, reply protocol.ReplyRequest) error {
	node.mutex.Lock()
	index := slices.IndexFunc(node.state.Delivered, func(message protocol.Message) bool { return message.ID == reply.Message })
	if index < 0 {
		node.mutex.Unlock()
		return fmt.Errorf("no delivered message has the id %s", reply.Message)
	}
	original := node.state.Delivered[index]
	node.mutex.Unlock()
	if id := original.From.DeviceID; id != "" {
		if _, paired := node.nameOf(id); !paired {
			return errNotPaired
		}
	}
	if target := cmp.Or(original.From.Mailbox, original.From.Session); target != "" {
		_, err := node.send(ctx, protocol.Message{Target: target, DeviceID: original.From.DeviceID, From: reply.From, InReplyTo: original.ID, Text: reply.Text})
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
	expired := func(message protocol.Message) bool { return node.now().Sub(message.SentAt) > messageLifetime }
	ended := func(session protocol.Session) bool {
		return tableError == nil && session.ProcessID != 0 && table[session.ProcessID].Name != session.ProcessName
	}
	node.mutex.Lock()
	stale := slices.ContainsFunc(node.state.Sessions, ended) ||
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
	node.forgetTemporaryDevices()
	node.joinStandingDevice(ctx)
	node.refreshDevices(ctx)
	node.forward(ctx)
	return len(node.ownSessions()), err
}

func errUnknownSession(id string) error { return fmt.Errorf("no session here has the id %s", id) }
