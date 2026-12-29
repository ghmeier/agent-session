package node

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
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
	keySize            = 32
	secretLength       = 16
	addressLimit       = 16

	joinTimeout       = 10 * time.Second
	joinRetryInterval = time.Minute
	firstGreetings    = 5
	greetingPause     = 100 * time.Millisecond
	seenPrecision     = time.Minute
	absentAfter       = 10 * time.Minute

	cloudName       = "cloud-"
	cloudNameLength = 4
)

type Device struct {
	Hub        bool      `json:"hub,omitempty"`
	Enrollment string    `json:"enrollment,omitempty"`
	Expires    time.Time `json:"expires,omitzero"`
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	protocol.Route
	Temporary bool      `json:"temporary,omitempty"`
	Reusable  bool      `json:"reusable,omitempty"`
	LastSeen  time.Time `json:"last_seen,omitzero"`
}

type network interface {
	Start(relay string) (id string, err error)
	Stop()
	Addresses() []string
	Dial(ctx context.Context, device string, route protocol.Route) (net.Conn, error)
}

var (
	codeEncoding       = base32.StdEncoding.WithPadding(base32.NoPadding)
	errNotAnInvitation = errors.New("that is not an invitation; copy the whole code that the other device printed, and use the same version of ase on both")
)

type invitation struct {
	secret  string
	expires time.Time
	usedBy  string
}

var errNotPaired = errors.New("this device is not paired with that one")

func (node *Node) peer(device Device) *client.Client {
	return client.New(func(ctx context.Context) (net.Conn, error) {
		return node.network.Dial(ctx, device.ID, device.Route)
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

func (node *Node) route() protocol.Route {
	return protocol.Route{Relay: node.relay(), Addresses: node.network.Addresses()}
}

func (node *Node) listDevices() protocol.DeviceList {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	list := protocol.DeviceList{Name: node.device, Relay: node.state.Relay, Devices: []protocol.Device{}}
	list.Events = slices.Clone(node.state.Events)
	list.Problem = node.problem
	if node.ticket != nil && !node.now().Before(node.ticket.Proof.Expires()) {
		list.Problem = "This machine's cloud membership has expired. Start a fresh machine to join again."
	}
	for _, g := range node.state.Grants {
		if !g.Revoked {
			list.Environments = append(list.Environments, g.Name)
		}
	}
	for _, device := range node.state.Devices {
		if device.expired(node.now()) {
			continue
		}
		_, reachable := node.remote[device.ID]
		list.Devices = append(list.Devices, protocol.Device{
			Hub: device.Hub, Environment: node.environment(device.Enrollment), Expires: device.Expires,
			Name: device.Name, Reachable: reachable, Temporary: device.Temporary, Reusable: device.Reusable,
		})
	}
	for _, device := range node.sharedDevices() {
		list.Devices = append(list.Devices, protocol.Device{Name: device.Name, Reachable: true, Through: device.through})
	}
	return list
}

func (node *Node) invite() (protocol.Invitation, error) {
	if node.ticket != nil {
		return protocol.Invitation{}, errCloud
	}
	node.joining.Add(1)
	defer node.joining.Add(-1)
	id, err := node.startNetwork()
	if err != nil {
		return protocol.Invitation{}, err
	}
	created := invitation{secret: rand.Text()[:secretLength], expires: node.now().Add(invitationLifetime)}
	node.mutex.Lock()
	node.invitations = append(node.openInvitations(), created)
	node.mutex.Unlock()
	code, err := encodeInvitation(id, created.secret, node.route())
	return protocol.Invitation{Code: code}, err
}

func (node *Node) inviteReusably() (protocol.Invitation, error) {
	if node.ticket != nil {
		return protocol.Invitation{}, errCloud
	}
	if node.relay() == "" {
		return protocol.Invitation{}, errors.New("a reusable code needs a relay, because this device's addresses change; set one with ase device relay <url>")
	}
	node.joining.Add(1)
	defer node.joining.Add(-1)
	id, err := node.startNetwork()
	if err != nil {
		return protocol.Invitation{}, err
	}
	var secret string
	if err := node.change(func(state *state) error {
		if state.Reusable == "" {
			state.Reusable = rand.Text()[:secretLength]
		}
		secret = state.Reusable
		return nil
	}); err != nil {
		return protocol.Invitation{}, err
	}
	code, err := encodeInvitation(id, secret, node.route())
	return protocol.Invitation{Code: code}, err
}

func (node *Node) revoke() error {
	return node.change(func(state *state) error {
		state.Reusable = ""
		for _, device := range slices.Clone(state.Devices) {
			if device.Temporary && device.Enrollment == "" {
				node.remove(state, device.ID)
			}
		}
		return nil
	})
}

func (node *Node) acceptsNewDevices() bool {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	return node.state.Reusable != "" || node.hasCloud()
}

func (node *Node) forgetTemporaryDevices() {
	forgotten := func(device Device) bool { return device.Temporary && node.now().Sub(device.LastSeen) > messageLifetime }
	if !slices.ContainsFunc(node.devices(), forgotten) {
		return
	}
	node.change(func(state *state) error {
		for _, device := range slices.Clone(state.Devices) {
			if forgotten(device) {
				node.forget(state, device.ID)
			}
		}
		return nil
	})
}

func (node *Node) joinStandingDevice(ctx context.Context) {
	if node.standingCode == "" || node.now().Sub(node.lastJoinTry) < joinRetryInterval {
		return
	}
	id, _, _, err := decodeInvitation(node.standingCode)
	if err != nil {
		return
	}
	if node.isConnected(id) {
		return
	}
	node.lastJoinTry = node.now()
	ctx, cancel := context.WithTimeout(ctx, joinTimeout)
	defer cancel()
	if _, err := node.join(ctx, node.standingCode); err != nil {
		return
	}
	// The other device closes the connection that paired, which can take the first greeting with it.
	for range firstGreetings {
		if node.refreshDevices(ctx); node.isConnected(id) {
			return
		}
		time.Sleep(greetingPause)
	}
}

func (node *Node) isConnected(id string) bool {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	_, connected := node.remote[id]
	return connected
}

// A person may have to read the code from one screen and type it on another, so it holds only what pairing needs.
func encodeInvitation(id, secret string, route protocol.Route) (string, error) {
	key, err := hex.DecodeString(id)
	if err != nil {
		return "", err
	}
	places := []string{route.Relay}
	if route.Relay == "" {
		places = slices.DeleteFunc(slices.Clone(route.Addresses), func(address string) bool { return strings.HasPrefix(address, "[") })
	}
	return codeEncoding.EncodeToString(key) + secret + "@" + strings.Join(places, ","), nil
}

func decodeInvitation(code string) (id, secret string, route protocol.Route, err error) {
	device, places, _ := strings.Cut(strings.TrimSpace(code), "@")
	device = strings.ToUpper(device)
	keyLength := codeEncoding.EncodedLen(keySize)
	if len(device) != keyLength+secretLength {
		return "", "", route, errNotAnInvitation
	}
	key, err := codeEncoding.DecodeString(device[:keyLength])
	if err != nil {
		return "", "", route, errNotAnInvitation
	}
	if strings.Contains(places, "://") {
		route.Relay = places
	} else {
		route.Addresses = strings.Split(places, ",")
	}
	return hex.EncodeToString(key), device[keyLength:], usable(route), nil
}

func (node *Node) openInvitations() []invitation {
	return slices.DeleteFunc(slices.Clone(node.invitations), func(open invitation) bool { return node.now().After(open.expires) })
}

func (node *Node) join(ctx context.Context, code string) (protocol.Device, error) {
	if node.ticket != nil {
		return protocol.Device{}, errCloud
	}
	id, secret, route, err := decodeInvitation(code)
	if err != nil {
		return protocol.Device{}, err
	}
	node.joining.Add(1)
	defer node.joining.Add(-1)
	if node.relay() == "" && route.Relay != "" {
		if err := node.setRelay(route.Relay); err != nil {
			return protocol.Device{}, err
		}
	}
	ownID, err := node.startNetwork()
	if err != nil {
		return protocol.Device{}, err
	}
	if ownID == id {
		return protocol.Device{}, errors.New("this invitation is from this device; run join on the other one")
	}
	inviter := Device{ID: id, Route: route}
	answer, err := node.peer(inviter).Pair(ctx, protocol.PairRequest{Secret: secret, Name: node.name(), Route: node.route()})
	var unreachable client.ConnectionError
	if errors.As(err, &unreachable) {
		return protocol.Device{}, fmt.Errorf("the other device could not be reached; both need to be awake, and on the same network or tailnet, or on a relay that both can use (%w)", unreachable.Err)
	}
	if err != nil {
		return protocol.Device{}, err
	}
	inviter.Name, inviter.Reusable = answer.Name, answer.Reusable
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
	reusable := node.state.Reusable
	node.mutex.Unlock()
	temporary := accepted < 0 && reusable != "" && subtle.ConstantTimeCompare([]byte(reusable), []byte(request.Secret)) == 1
	if accepted < 0 && !temporary {
		return protocol.PairAnswer{}, errors.New("the invitation was used or has expired; make a new one with ase device invite")
	}
	_, err := node.addDevice(Device{ID: id, Name: request.Name, Route: usable(request.Route), Temporary: temporary, Reusable: temporary, LastSeen: node.now()})
	return protocol.PairAnswer{Name: node.name(), Reusable: temporary}, err
}

func (node *Node) addDevice(device Device) (name string, err error) {
	device.Name = oneLine(device.Name, nameLimit)
	if device.Name == "" {
		device.Name = "device"
	}
	err = node.change(func(state *state) error {
		if known := state.device(withID(device.ID)); known != nil && (known.Enrollment != "" || known.Hub) {
			return errors.New("remove this device before pairing it again")
		}
		if known := state.device(withID(device.ID)); known != nil && !known.Temporary {
			device.Temporary = false
		}
		state.Devices = slices.DeleteFunc(state.Devices, withID(device.ID))
		state.Removed = slices.DeleteFunc(state.Removed, func(id string) bool { return id == device.ID })
		delete(node.sharedNames, device.ID)
		device.Name = node.freeName(device.Name)
		state.Devices = append(state.Devices, device)
		node.remote[device.ID] = protocol.DeviceStatus{}
		return nil
	})
	return device.Name, err
}

func (node *Node) removeDevice(name string) error {
	return node.change(func(state *state) error {
		device := state.device(withName(name))
		if device == nil {
			for _, shared := range node.sharedDevices() {
				if shared.Name == name {
					return fmt.Errorf("%s is not paired with this device; it is reached through %s, so remove it there", name, shared.through)
				}
			}
			return fmt.Errorf("no paired device is named %s", name)
		}
		removedID := device.ID
		if device.Hub {
			for i, g := range state.Grants {
				if slices.Contains(g.Hubs, removedID) {
					node.revokeGrant(&state.Grants[i])
				}
			}
		}
		node.remove(state, removedID)
		return nil
	})
}

func (node *Node) remove(state *state, id string) {
	node.forget(state, id)
	state.Removed = append(state.Removed, id)
}

func (node *Node) forget(state *state, id string) {
	delete(node.remote, id)
	state.Devices = slices.DeleteFunc(state.Devices, withID(id))
	state.Pending = slices.DeleteFunc(state.Pending, func(message protocol.Message) bool {
		return slices.Contains([]string{message.DeviceID, message.ThroughID, message.From.DeviceID, message.From.ThroughID}, id)
	})
	node.invitations = slices.DeleteFunc(node.invitations, func(open invitation) bool { return open.usedBy == id })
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
	return node.startNetworkWith(node.relay())
}

func (node *Node) startNetworkWith(relay string) (id string, err error) {
	id, err = node.network.Start(relay)
	if err == nil {
		node.mutex.Lock()
		node.id = id
		if node.standingCode != "" || node.ticket != nil {
			node.rename(cloudName + id[:cloudNameLength])
		}
		node.mutex.Unlock()
	}
	return id, err
}

func (node *Node) rename(name string) {
	node.device = name
	for index := range node.state.Sessions {
		node.state.Sessions[index].Device = name
	}
}

func (node *Node) name() string {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	return node.device
}

func (node *Node) keepConnected() error {
	node.connecting.Lock()
	defer node.connecting.Unlock()
	node.mutex.Lock()
	node.invitations = node.openInvitations()
	needed := len(node.state.Devices) > 0 || len(node.invitations) > 0 || node.state.Reusable != "" || node.hasCloud() || node.joining.Load() > 0
	relay := node.state.Relay
	node.mutex.Unlock()
	if !needed {
		node.network.Stop()
		return nil
	}
	_, err := node.startNetworkWith(relay)
	return err
}

// Agents read these names in their instructions, so another device cannot put anything else there.
var mailboxName = regexp.MustCompile(`^@[A-Za-z0-9_-]{1,40}$`)

func (node *Node) refreshDevices(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, peerTimeout)
	defer cancel()
	route := node.route()
	var group sync.WaitGroup
	for _, device := range node.devices() {
		if device.expired(node.now()) || device.Temporary && node.now().Sub(device.LastSeen) > absentAfter {
			node.mutex.Lock()
			delete(node.remote, device.ID)
			node.mutex.Unlock()
			continue
		}
		group.Go(func() {
			status, err := node.peer(device).Greet(ctx, protocol.Greeting{Route: route})
			node.mutex.Lock()
			defer node.mutex.Unlock()
			if node.active(device.ID) == nil {
				return
			}
			if err != nil {
				delete(node.remote, device.ID)
				return
			}
			node.mergeGrants(device.ID, status.Grants)
			status.Grants = nil
			if device.Temporary {
				status.Shared = nil
			}
			node.learnRoute(device.ID, status.Route)
			for index := range status.Sessions {
				session := &status.Sessions[index]
				session.Device, session.DeviceID, session.Through = device.Name, device.ID, ""
			}
			status.Mailboxes = validMailboxes(status.Mailboxes)
			node.remote[device.ID] = status
		})
	}
	group.Wait()
}

func (node *Node) greeted(id string, greeting protocol.Greeting) (protocol.DeviceStatus, error) {
	route, sessions := node.route(), withoutPlaces(described(node.ownSessions()))
	node.mutex.Lock()
	defer node.mutex.Unlock()
	if node.active(id) == nil {
		return protocol.DeviceStatus{}, errNotPaired
	}
	node.learnRoute(id, greeting.Route)
	if device := node.state.device(withID(id)); device != nil && device.Temporary && node.now().Sub(device.LastSeen) > seenPrecision {
		device.LastSeen = node.now()
		node.save()
	}
	return protocol.DeviceStatus{
		Grants: node.grantsFor(id), Route: route, Sessions: sessions, Mailboxes: node.ownMailboxes(),
		AcceptsPassedOn: true, Shared: node.devicesToShareWith(id),
	}, nil
}

func (node *Node) learnRoute(id string, route protocol.Route) {
	route = usable(route)
	device := node.state.device(withID(id))
	if device == nil || device.Relay == route.Relay && slices.Equal(device.Addresses, route.Addresses) {
		return
	}
	device.Route = route
	node.save()
}

var deviceID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func usable(route protocol.Route) protocol.Route {
	if route.Relay != "" && validateRelay(route.Relay) != nil {
		route.Relay = ""
	}
	route.Addresses = slices.DeleteFunc(slices.Clone(route.Addresses), func(address string) bool {
		_, err := netip.ParseAddrPort(address)
		return err != nil
	})
	route.Addresses = route.Addresses[:min(len(route.Addresses), addressLimit)]
	return route
}

func oneLine(text string, limit int) string {
	words := []rune(strings.Join(strings.Fields(text), " "))
	return string(words[:min(len(words), limit)])
}
