package node

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/protocol"
)

const (
	invitationLifetime = 10 * time.Minute
	nameLimit          = 40
)

type Device struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Relay string `json:"relay,omitempty"`
}

type network interface {
	Start(relay string) (id string, err error)
	Stop()
	Dial(ctx context.Context, device, relay string) (net.Conn, error)
}

type invitation struct {
	secret  string
	expires time.Time
	usedBy  string
}

var errNotPaired = errors.New("this device is not paired with that one")

func (node *Node) peer(device Device) *client.Client {
	return client.New(func(ctx context.Context) (net.Conn, error) {
		return node.network.Dial(ctx, device.ID, device.Relay)
	})
}

func (node *Node) devices() []Device {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	return slices.Clone(node.state.Devices)
}

func (state *state) device(matches func(device Device) bool) *Device {
	index := slices.IndexFunc(state.Devices, matches)
	if index < 0 {
		return nil
	}
	return &state.Devices[index]
}

func withID(id string) func(Device) bool { return func(device Device) bool { return device.ID == id } }
func withName(name string) func(Device) bool {
	return func(device Device) bool { return device.Name == name }
}

func (node *Node) relay() string {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	return node.state.Relay
}

func (node *Node) listDevices() protocol.DeviceList {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	list := protocol.DeviceList{Name: node.device, Relay: node.state.Relay, Devices: []protocol.Device{}}
	for _, device := range node.state.Devices {
		_, reachable := node.remote[device.ID]
		list.Devices = append(list.Devices, protocol.Device{Name: device.Name, Reachable: reachable})
	}
	return list
}

func (node *Node) invite() (protocol.Invitation, error) {
	relay := node.relay()
	node.joining.Add(1)
	defer node.joining.Add(-1)
	id, err := node.startNetwork()
	if err != nil {
		return protocol.Invitation{}, err
	}
	created := invitation{secret: rand.Text(), expires: node.now().Add(invitationLifetime)}
	node.mutex.Lock()
	node.invitations = append(node.openInvitations(), created)
	node.mutex.Unlock()
	code := id + "." + created.secret
	if relay != "" {
		code += "@" + relay
	}
	return protocol.Invitation{Code: code}, nil
}

func (node *Node) openInvitations() []invitation {
	return slices.DeleteFunc(slices.Clone(node.invitations), func(open invitation) bool { return node.now().After(open.expires) })
}

func (node *Node) join(ctx context.Context, code string) (protocol.Device, error) {
	address, relay, _ := strings.Cut(strings.TrimSpace(code), "@")
	id, secret, complete := strings.Cut(address, ".")
	if !complete || id == "" || secret == "" || strings.ContainsAny(address, " \t\n") {
		return protocol.Device{}, errors.New("that is not an invitation; copy the whole code that the other device printed")
	}
	if relay != "" {
		if err := validateRelay(relay); err != nil {
			return protocol.Device{}, err
		}
	}
	node.joining.Add(1)
	defer node.joining.Add(-1)
	own := node.relay()
	if own == "" && relay != "" {
		if err := node.setRelay(relay); err != nil {
			return protocol.Device{}, err
		}
		own = relay
	}
	ownID, err := node.startNetwork()
	if err != nil {
		return protocol.Device{}, err
	}
	if ownID == id {
		return protocol.Device{}, errors.New("this invitation is from this device; run join on the other one")
	}
	inviter := Device{ID: id, Relay: relay}
	answer, err := node.peer(inviter).Pair(ctx, protocol.PairRequest{Secret: secret, Name: node.device, Relay: own})
	var unreachable client.ConnectionError
	if errors.As(err, &unreachable) {
		return protocol.Device{}, errors.New("the other device could not be reached; both need to be awake, and on the same network or on a relay that both can use")
	}
	if err != nil {
		return protocol.Device{}, err
	}
	inviter.Name = answer.Name
	name, err := node.addDevice(inviter)
	return protocol.Device{Name: name, Reachable: true}, err
}

func (node *Node) pair(id string, request protocol.PairRequest) (protocol.PairAnswer, error) {
	node.mutex.Lock()
	open := node.openInvitations()
	accepted := slices.IndexFunc(open, func(invitation invitation) bool {
		return subtle.ConstantTimeCompare([]byte(invitation.secret), []byte(request.Secret)) == 1 && (invitation.usedBy == "" || invitation.usedBy == id)
	})
	if accepted >= 0 {
		open[accepted].usedBy = id
	}
	node.invitations = open
	node.mutex.Unlock()
	if accepted < 0 {
		return protocol.PairAnswer{}, errors.New("the invitation was used or has expired; make a new one with agent-session device invite")
	}
	if request.Relay != "" && validateRelay(request.Relay) != nil {
		request.Relay = ""
	}
	_, err := node.addDevice(Device{ID: id, Name: request.Name, Relay: request.Relay})
	return protocol.PairAnswer{Name: node.device}, err
}

func (node *Node) addDevice(device Device) (name string, err error) {
	device.Name = oneLine(device.Name, nameLimit)
	if device.Name == "" {
		device.Name = "device"
	}
	err = node.change(func(state *state) error {
		state.Devices = slices.DeleteFunc(state.Devices, withID(device.ID))
		wanted := device.Name
		for number := 2; device.Name == node.device || state.device(withName(device.Name)) != nil; number++ {
			device.Name = fmt.Sprintf("%s-%d", wanted, number)
		}
		state.Devices = append(state.Devices, device)
		node.remote[device.ID] = nil
		return nil
	})
	return device.Name, err
}

func (node *Node) removeDevice(name string) error {
	return node.change(func(state *state) error {
		device := state.device(withName(name))
		if device == nil {
			return fmt.Errorf("no paired device is named %s", name)
		}
		id := device.ID
		delete(node.remote, id)
		state.Devices = slices.DeleteFunc(state.Devices, withID(id))
		state.Pending = slices.DeleteFunc(state.Pending, func(message protocol.Message) bool { return message.DeviceID == id })
		node.invitations = slices.DeleteFunc(node.invitations, func(open invitation) bool { return open.usedBy == id })
		return nil
	})
}

func (node *Node) setRelay(relay string) error {
	if relay != "" {
		if err := validateRelay(relay); err != nil {
			return err
		}
	}
	if err := node.change(func(state *state) error {
		state.Relay = relay
		return nil
	}); err != nil {
		return err
	}
	return node.keepConnected()
}

func validateRelay(relay string) error {
	address, err := url.Parse(relay)
	if err != nil || address.Host == "" || address.Scheme != "https" && address.Scheme != "http" || strings.ContainsAny(relay, " \t\n") {
		return fmt.Errorf("a relay is a web address such as https://relay.example.com, not %q", relay)
	}
	if _, hasPassword := address.User.Password(); hasPassword {
		return errors.New("a relay address takes only a token before the @, as in https://<token>@relay.example.com")
	}
	return nil
}

func (node *Node) startNetwork() (id string, err error) {
	node.connecting.Lock()
	defer node.connecting.Unlock()
	return node.network.Start(node.relay())
}

func (node *Node) keepConnected() error {
	node.connecting.Lock()
	defer node.connecting.Unlock()
	node.mutex.Lock()
	node.invitations = node.openInvitations()
	needed := len(node.state.Devices) > 0 || len(node.invitations) > 0 || node.joining.Load() > 0
	relay := node.state.Relay
	node.mutex.Unlock()
	if !needed {
		node.network.Stop()
		return nil
	}
	_, err := node.network.Start(relay)
	return err
}

func (node *Node) refreshDevices(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, peerTimeout)
	defer cancel()
	relay := node.relay()
	var group sync.WaitGroup
	for _, device := range node.devices() {
		group.Go(func() {
			status, err := node.peer(device).Greet(ctx, protocol.Greeting{Relay: relay})
			node.mutex.Lock()
			defer node.mutex.Unlock()
			if node.state.device(withID(device.ID)) == nil {
				return
			}
			if err != nil {
				delete(node.remote, device.ID)
				return
			}
			node.learnRelay(device.ID, status.Relay)
			for index := range status.Sessions {
				status.Sessions[index].Device, status.Sessions[index].DeviceID = device.Name, device.ID
			}
			node.remote[device.ID] = status.Sessions
		})
	}
	group.Wait()
}

func (node *Node) greeted(id string, greeting protocol.Greeting) protocol.DeviceStatus {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	node.learnRelay(id, greeting.Relay)
	status := protocol.DeviceStatus{Relay: node.state.Relay, Sessions: slices.Clone(node.state.Sessions)}
	for index := range status.Sessions {
		status.Sessions[index].Directory, status.Sessions[index].ProcessID, status.Sessions[index].ProcessName = "", 0, ""
	}
	return status
}

func (node *Node) learnRelay(id, relay string) {
	device := node.state.device(withID(id))
	if device == nil || device.Relay == relay || relay != "" && validateRelay(relay) != nil {
		return
	}
	device.Relay = relay
	node.save()
}

func oneLine(text string, limit int) string {
	words := []rune(strings.Join(strings.Fields(text), " "))
	return string(words[:min(len(words), limit)])
}
