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
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/process"
	"github.com/ghmeier/agent-session/internal/protocol"
)

const (
	messageLifetime = 7 * 24 * time.Hour
	peerTimeout     = 3 * time.Second
)

type state struct {
	Sessions  []protocol.Session `json:"sessions"`
	Pending   []protocol.Message `json:"pending"`
	Delivered []protocol.Message `json:"delivered"`
}

type Node struct {
	device  string
	path    string
	peers   map[string]*client.Client
	running func() (process.Table, error)
	now     func() time.Time

	mutex   sync.Mutex
	state   state
	waiters map[string]int
	changed chan struct{}
}

func New(device, directory string, peers map[string]*client.Client) (*Node, error) {
	node := &Node{
		device: device, path: filepath.Join(directory, "state.json"), peers: peers,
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

func (node *Node) sessions(ctx context.Context) []protocol.Session {
	ctx, cancel := context.WithTimeout(ctx, peerTimeout)
	defer cancel()
	var mutex sync.Mutex
	var group sync.WaitGroup
	sessions := node.ownSessions()
	for device, peer := range node.peers {
		group.Go(func() {
			listed, err := peer.Sessions(ctx)
			if err != nil {
				return
			}
			for index := range listed {
				listed[index].Device = device
			}
			mutex.Lock()
			defer mutex.Unlock()
			sessions = append(sessions, listed...)
		})
	}
	group.Wait()
	return sessions
}

func (node *Node) send(ctx context.Context, message protocol.Message) (protocol.SendResult, error) {
	message.Target, message.Text = strings.TrimSpace(message.Target), strings.TrimSpace(message.Text)
	if message.Target == "" || message.Text == "" {
		return protocol.SendResult{}, errors.New("a message needs a target and a text")
	}
	message.ID, message.SentAt = strings.ToLower(rand.Text()[:12]), node.now()
	if err := node.accept(message); err != nil {
		return protocol.SendResult{}, err
	}
	sessions := node.sessions(ctx)
	recipient, found := node.recipient(message, sessions)
	node.forward(ctx, sessions)
	if !found {
		return protocol.SendResult{}, nil
	}
	return protocol.SendResult{Recipient: &recipient}, nil
}

func (node *Node) recipient(message protocol.Message, sessions []protocol.Session) (protocol.Session, bool) {
	if recipient, found := message.Recipient(node.ownSessions()); found {
		return recipient, true
	}
	return message.Recipient(sessions)
}

func (node *Node) accept(message protocol.Message) error {
	if message.ID == "" {
		return errors.New("a message needs an id")
	}
	return node.change(func(state *state) error {
		if !state.has(message.ID) {
			state.Pending = append(state.Pending, message)
		}
		return nil
	})
}

func (node *Node) forward(ctx context.Context, sessions []protocol.Session) {
	node.mutex.Lock()
	pending := slices.Clone(node.state.Pending)
	node.mutex.Unlock()
	for _, message := range pending {
		recipient, found := node.recipient(message, sessions)
		if !found || recipient.Device == node.device {
			continue
		}
		message.Target = recipient.ID
		sending, cancel := context.WithTimeout(ctx, peerTimeout)
		_, err := node.peers[recipient.Device].Send(sending, message)
		cancel()
		if err == nil {
			node.change(func(state *state) error {
				state.Pending = withoutMessage(state.Pending, message.ID)
				return nil
			})
		}
	}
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
	for _, message := range node.state.Pending {
		if recipient, found := message.Recipient(node.state.Sessions); found && recipient.ID == id {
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

func (node *Node) inbox(mailbox string) []protocol.Message {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	messages := []protocol.Message{}
	for _, message := range node.state.Pending {
		if message.Target == mailbox {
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
	if target := cmp.Or(original.From.Mailbox, original.From.Session); target != "" {
		_, err := node.send(ctx, protocol.Message{Target: target, From: reply.From, InReplyTo: original.ID, Text: reply.Text})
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
	if len(node.peers) > 0 {
		node.forward(ctx, node.sessions(ctx))
	}
	return len(node.ownSessions()), err
}

func errUnknownSession(id string) error { return fmt.Errorf("no session here has the id %s", id) }
