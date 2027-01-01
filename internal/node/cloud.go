package node

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/ghmeier/agent-session/internal/enrollment"
	"github.com/ghmeier/agent-session/internal/protocol"
)

const (
	eventLimit    = 128
	refusalLimit  = 32
	refusedAction = "refused"
)

var errCloud = errors.New("cloud membership refused or expired")

func (device Device) expired(now time.Time) bool {
	return !device.Expires.IsZero() && !now.Before(device.Expires)
}

// The following state lookups run under node.mutex. Check the deadline at use,
// even between maintenance passes and on connections opened before expiration.
func (node *Node) active(id string) *Device {
	device := node.state.device(withID(id))
	if device == nil || device.expired(node.now()) {
		return nil
	}
	if device.Enrollment != "" && device.Temporary {
		grant := node.state.grant(device.Enrollment)
		if grant == nil || grant.Revoked || device.Expires.IsZero() {
			return nil
		}
	}
	if device.Enrollment != "" && !device.Temporary && (node.ticket == nil || node.ticket.Grant.Key != device.Enrollment || !node.now().Before(node.ticket.Proof.Expires())) {
		return nil
	}
	return device
}

func (device Device) membership() protocol.Membership {
	if !device.Temporary {
		return protocol.Membership{}
	}
	return protocol.Membership{Enrollment: device.Enrollment, Expires: device.Expires}
}

// A recipient might not administer the origin's environment. Always honor
// its deadline and any revocation already known locally.
func (node *Node) permits(membership protocol.Membership) bool {
	if membership.Enrollment == "" {
		return membership.Expires.IsZero()
	}
	grant := node.state.grant(membership.Enrollment)
	return (grant == nil || !grant.Revoked) && node.now().Before(membership.Expires)
}

func (node *Node) hasCloud() bool {
	if node.ticket != nil && node.now().Before(node.ticket.Proof.Expires()) {
		return true
	}
	return slices.ContainsFunc(node.state.Grants, func(grant enrollment.Grant) bool { return !grant.Revoked }) ||
		slices.ContainsFunc(node.state.Devices, func(device Device) bool { return device.Hub })
}

func (node *Node) environment(key string) string {
	if node.ticket != nil && node.ticket.Grant.Key == key {
		return node.ticket.Grant.Name
	}
	if grant := node.state.grant(key); grant != nil {
		return grant.Name
	}
	return ""
}

func (state *state) grant(key string) *enrollment.Grant {
	for index := range state.Grants {
		if state.Grants[index].Key == key {
			return &state.Grants[index]
		}
	}
	return nil
}

func (node *Node) record(action, name, id string) {
	// admit restores the old list if saving fails, so do not edit it in place.
	events := append(slices.Clone(node.state.Events), protocol.Event{At: node.now().UTC(), Action: action, Environment: name, Device: id})
	// A revoked machine retries every minute. Its refusals must not push out
	// the revocation, or the enrollments that came before it.
	refused := func(event protocol.Event) bool { return event.Action == refusedAction }
	for count(events, refused) > refusalLimit {
		oldest := slices.IndexFunc(events, refused)
		events = slices.Delete(events, oldest, oldest+1)
	}
	node.state.Events = events[max(0, len(events)-eventLimit):]
}

func count(events []protocol.Event, matches func(protocol.Event) bool) (found int) {
	for _, event := range events {
		if matches(event) {
			found++
		}
	}
	return found
}

// Admission changes only affect the device, grant and event lists. Hold the
// lock until the decision is durable. A failed write must not confer access.
// Revocations intentionally remain in force in memory even if saving fails.
func (node *Node) admit(apply func(*state) error) error {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	before := node.state
	before.Devices = slices.Clone(before.Devices)
	if err := apply(&node.state); err != nil {
		return err
	}
	if err := node.save(); err != nil {
		for _, device := range node.state.Devices[len(before.Devices):] {
			delete(node.remote, device.ID)
		}
		node.state = before
		return err
	}
	return nil
}

func (node *Node) trustHub(name string) error {
	return node.admit(func(state *state) error {
		device := state.device(withName(name))
		if node.ticket != nil || node.standingCode != "" || device == nil || device.Temporary || device.Reusable || device.Enrollment != "" {
			return errors.New("only a directly paired personal device can be a hub")
		}
		device.Hub = true
		node.record("trusted-hub", "", device.ID)
		return nil
	})
}

// Tailscale gives each device addresses in these ranges and does not change them.
var tailnetRanges = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48")}

func onTailnet(addresses []string) []string {
	return slices.DeleteFunc(slices.Clone(addresses), func(address string) bool {
		parsed, err := netip.ParseAddrPort(address)
		return err != nil || !slices.ContainsFunc(tailnetRanges, func(tailnet netip.Prefix) bool { return tailnet.Contains(parsed.Addr()) })
	})
}

func (node *Node) cloudInvite(name string) (protocol.Invitation, error) {
	if err := enrollment.ValidateName(name); err != nil {
		return protocol.Invitation{}, err
	}
	if node.ticket != nil || node.standingCode != "" {
		return protocol.Invitation{}, errCloud
	}
	node.joining.Add(1)
	defer node.joining.Add(-1)
	id, err := node.startNetwork()
	if err != nil {
		return protocol.Invitation{}, err
	}
	addresses := node.network.Addresses()
	var invite protocol.Invitation
	err = node.admit(func(state *state) error {
		if state.Relay != "" && !secureRelay(state.Relay) {
			return errors.New("a cloud environment needs the relay to use HTTPS")
		}
		for _, grant := range state.Grants {
			if grant.Name == name && !grant.Revoked {
				return fmt.Errorf("revoke %s before replacing its setup credential", name)
			}
		}
		hubs := []string{id}
		places := enrollment.Places{Relay: state.Relay, Addresses: map[string][]string{}}
		if own := onTailnet(addresses); len(own) > 0 {
			places.Addresses[id] = own
		} else if state.Relay == "" {
			return errors.New("cloud machines cannot reach this device; connect it to Tailscale or set an HTTPS relay first")
		}
		for _, device := range state.Devices {
			if !device.Hub {
				continue
			}
			hubs = append(hubs, device.ID)
			if known := onTailnet(device.Addresses); len(known) > 0 {
				places.Addresses[device.ID] = known
			} else if state.Relay == "" {
				return fmt.Errorf("cloud machines cannot reach the hub %s; connect it to Tailscale or set an HTTPS relay first", device.Name)
			}
		}
		grant, code, err := enrollment.Issue(name, places, hubs)
		if err != nil {
			return err
		}
		state.Grants = append(state.Grants, grant)
		node.record("created", name, id)
		invite.Code = code
		return nil
	})
	return invite, err
}

func (node *Node) revokeCloud(name string) error {
	return node.change(func(state *state) error {
		found := false
		for index := range state.Grants {
			if state.Grants[index].Name == name {
				found = true
				node.revokeGrant(&state.Grants[index])
			}
		}
		if !found {
			return errors.New("unknown cloud environment")
		}
		return nil
	})
}

func (node *Node) revokeGrant(grant *enrollment.Grant) {
	if grant.Revoked {
		return
	}
	grant.Revoked = true
	node.record("revoked", grant.Name, "")
	node.state.Pending = slices.DeleteFunc(node.state.Pending, func(message protocol.Message) bool {
		return message.From.Enrollment == grant.Key || message.Destination.Enrollment == grant.Key
	})
	for _, device := range slices.Clone(node.state.Devices) {
		if device.Enrollment == grant.Key {
			node.remove(&node.state, device.ID)
		}
	}
}

// Both ends must explicitly trust the other. Only public records for the
// original set of hubs travel with greetings. A revocation always wins.
func (node *Node) grantsFor(id string) []enrollment.Grant {
	device := node.active(id)
	if device == nil || !device.Hub {
		return nil
	}
	var out []enrollment.Grant
	for _, grant := range node.state.Grants {
		if slices.Contains(grant.Hubs, id) {
			out = append(out, grant)
		}
	}
	return out
}

func (node *Node) mergeGrants(id string, incoming []enrollment.Grant) {
	device := node.active(id)
	if device == nil || !device.Hub {
		return
	}
	changed := false
	for _, grant := range incoming {
		if !grant.Valid() || !slices.Contains(grant.Hubs, node.id) || !slices.Contains(grant.Hubs, id) {
			continue
		}
		existing := node.state.grant(grant.Key)
		if existing == nil {
			// Only the issuing hub can introduce a new verifier. Any member
			// hub can relay a revocation, including before its grant arrives.
			if !grant.Revoked && grant.Hubs[0] != id {
				continue
			}
			revoked := grant.Revoked
			grant.Revoked = false
			node.state.Grants = append(node.state.Grants, grant)
			if revoked {
				node.revokeGrant(node.state.grant(grant.Key))
			} else {
				node.record("synchronized", grant.Name, id)
			}
			changed = true
		} else if !existing.Revoked && grant.Revoked && slices.Contains(existing.Hubs, id) {
			node.revokeGrant(existing)
			changed = true
		}
	}
	if changed {
		node.save()
	}
}

func (node *Node) enroll(id string, request protocol.CloudRequest) (protocol.PairAnswer, error) {
	var answer protocol.PairAnswer
	err := node.admit(func(state *state) error {
		grant := state.grant(request.Proof.Key)
		now := node.now()
		if grant == nil || !grant.Accepts(node.id, id, request.Proof, now) || slices.Contains(state.Removed, id) || id == node.id {
			// Bound the disk work caused by unauthenticated requests. Only the
			// transport identity and local environment name enter the history.
			if now.Sub(node.lastRefusal) >= time.Minute && deviceID.MatchString(id) {
				node.lastRefusal = now
				node.record(refusedAction, node.environment(request.Proof.Key), id)
				node.save()
			}
			return errCloud
		}
		answer = protocol.PairAnswer{Name: node.device, Reusable: true}
		if device := state.device(withID(id)); device != nil {
			if device.Enrollment != grant.Key || !device.Temporary || device.expired(now) || !device.Expires.Equal(request.Proof.Expires()) {
				return errCloud
			}
			device.LastSeen = now
			return nil
		}
		node.addCloudDevice(id, cloudName+id[:cloudNameLength], usable(request.Route), grant.Key, request.Proof.Expires(), true)
		node.record("enrolled", grant.Name, id)
		return nil
	})
	return answer, err
}

func (node *Node) addCloudDevice(id, name string, route protocol.Route, key string, expires time.Time, temporary bool) {
	delete(node.sharedNames, id)
	node.state.Devices = append(node.state.Devices, Device{
		ID: id, Name: node.freeName(name), Route: route, Temporary: temporary, Reusable: true,
		Enrollment: key, Expires: expires, LastSeen: node.now(),
	})
	node.remote[id] = protocol.DeviceStatus{}
}

func (node *Node) expireMemberships() {
	now := node.now()
	if !slices.ContainsFunc(node.devices(), func(device Device) bool { return device.expired(now) }) {
		return
	}
	node.change(func(state *state) error {
		for _, device := range slices.Clone(state.Devices) {
			if device.expired(now) {
				node.record("expired", node.environment(device.Enrollment), device.ID)
				node.forget(state, device.ID)
			}
		}
		return nil
	})
}

func (node *Node) joinHubs(ctx context.Context) {
	ticket := node.ticket
	now := node.now()
	if !now.Before(ticket.Proof.Expires()) || now.Sub(node.lastJoinTry) < joinRetryInterval {
		return
	}
	node.lastJoinTry = now
	id, err := node.startNetwork()
	if err != nil || id != ticket.Device {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, joinTimeout)
	defer cancel()
	request := protocol.CloudRequest{Proof: ticket.Proof, Route: node.route()}
	var group sync.WaitGroup
	for _, hub := range ticket.Grant.Hubs {
		node.mutex.Lock()
		removed := slices.Contains(node.state.Removed, hub)
		node.mutex.Unlock()
		if removed || node.isConnected(hub) {
			continue
		}
		group.Go(func() {
			route := usable(protocol.Route{Relay: ticket.Relay, Addresses: ticket.Addresses[hub]})
			answer, err := node.peer(Device{ID: hub, Route: route}).Enroll(ctx, request)
			if err != nil {
				return
			}
			node.admit(func(state *state) error {
				if slices.Contains(state.Removed, hub) || !node.now().Before(ticket.Proof.Expires()) {
					return errCloud
				}
				if state.device(withID(hub)) == nil {
					node.addCloudDevice(hub, answer.Name, route, ticket.Grant.Key, ticket.Proof.Expires(), false)
					node.record("joined", ticket.Grant.Name, hub)
				}
				return nil
			})
		})
	}
	group.Wait()
}
