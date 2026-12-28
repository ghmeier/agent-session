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

func (d Device) expired(now time.Time) bool { return !d.Expires.IsZero() && !now.Before(d.Expires) }

// The following state lookups run under node.mutex. Check the deadline at use,
// even between maintenance passes and on connections opened before expiration.
func (node *Node) active(id string) *Device {
	d := node.state.device(withID(id))
	if d == nil || d.expired(node.now()) {
		return nil
	}
	if d.Enrollment != "" && d.Temporary {
		g := node.state.grant(d.Enrollment)
		if g == nil || g.Revoked || d.Expires.IsZero() {
			return nil
		}
	}
	if d.Enrollment != "" && !d.Temporary && (node.ticket == nil || node.ticket.Grant.Key != d.Enrollment || !node.now().Before(node.ticket.Proof.Expires())) {
		return nil
	}
	return d
}

func (d Device) membership() protocol.Membership {
	if !d.Temporary {
		return protocol.Membership{}
	}
	return protocol.Membership{Enrollment: d.Enrollment, Expires: d.Expires}
}

// A recipient might not administer the origin's environment. Always honor
// its deadline and any revocation already known locally.
func (node *Node) permits(m protocol.Membership) bool {
	if m.Enrollment == "" {
		return m.Expires.IsZero()
	}
	g := node.state.grant(m.Enrollment)
	return (g == nil || !g.Revoked) && node.now().Before(m.Expires)
}

func (node *Node) hasCloud() bool {
	if node.ticket != nil && node.now().Before(node.ticket.Proof.Expires()) {
		return true
	}
	return slices.ContainsFunc(node.state.Grants, func(g enrollment.Grant) bool { return !g.Revoked }) ||
		slices.ContainsFunc(node.state.Devices, func(d Device) bool { return d.Hub })
}

func (node *Node) environment(key string) string {
	if node.ticket != nil && node.ticket.Grant.Key == key {
		return node.ticket.Grant.Name
	}
	if g := node.state.grant(key); g != nil {
		return g.Name
	}
	return ""
}

func (s *state) grant(key string) *enrollment.Grant {
	for i := range s.Grants {
		if s.Grants[i].Key == key {
			return &s.Grants[i]
		}
	}
	return nil
}

func (node *Node) record(action, name, id string) {
	// admit restores the old list if saving fails, so do not edit it in place.
	events := append(slices.Clone(node.state.Events), protocol.Event{At: node.now().UTC(), Action: action, Environment: name, Device: id})
	// A revoked machine retries every minute. Its refusals must not push out
	// the revocation, or the enrollments that came before it.
	refused := func(e protocol.Event) bool { return e.Action == refusedAction }
	for count(events, refused) > refusalLimit {
		oldest := slices.IndexFunc(events, refused)
		events = slices.Delete(events, oldest, oldest+1)
	}
	node.state.Events = events[max(0, len(events)-eventLimit):]
}

func count(events []protocol.Event, matches func(protocol.Event) bool) (found int) {
	for _, e := range events {
		if matches(e) {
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
		for _, d := range node.state.Devices[len(before.Devices):] {
			delete(node.remote, d.ID)
		}
		node.state = before
		return err
	}
	return nil
}

func (node *Node) trustHub(name string) error {
	return node.admit(func(s *state) error {
		d := s.device(withName(name))
		if node.ticket != nil || node.standingCode != "" || d == nil || d.Temporary || d.Reusable || d.Enrollment != "" {
			return errors.New("only a directly paired personal device can be a hub")
		}
		d.Hub = true
		node.record("trusted-hub", "", d.ID)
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
	err = node.admit(func(s *state) error {
		if s.Relay != "" && !secureRelay(s.Relay) {
			return errors.New("a cloud environment needs the relay to use HTTPS")
		}
		for _, g := range s.Grants {
			if g.Name == name && !g.Revoked {
				return fmt.Errorf("revoke %s before replacing its setup credential", name)
			}
		}
		hubs := []string{id}
		places := enrollment.Places{Relay: s.Relay, Addresses: map[string][]string{}}
		if own := onTailnet(addresses); len(own) > 0 {
			places.Addresses[id] = own
		} else if s.Relay == "" {
			return errors.New("cloud machines cannot reach this device; connect it to Tailscale or set an HTTPS relay first")
		}
		for _, d := range s.Devices {
			if !d.Hub {
				continue
			}
			hubs = append(hubs, d.ID)
			if known := onTailnet(d.Addresses); len(known) > 0 {
				places.Addresses[d.ID] = known
			} else if s.Relay == "" {
				return fmt.Errorf("cloud machines cannot reach the hub %s; connect it to Tailscale or set an HTTPS relay first", d.Name)
			}
		}
		g, code, err := enrollment.Issue(name, places, hubs)
		if err != nil {
			return err
		}
		s.Grants = append(s.Grants, g)
		node.record("created", name, id)
		invite.Code = code
		return nil
	})
	return invite, err
}

func (node *Node) revokeCloud(name string) error {
	return node.change(func(s *state) error {
		found := false
		for i := range s.Grants {
			if s.Grants[i].Name == name {
				found = true
				node.revokeGrant(&s.Grants[i])
			}
		}
		if !found {
			return errors.New("unknown cloud environment")
		}
		return nil
	})
}

func (node *Node) revokeGrant(g *enrollment.Grant) {
	if g.Revoked {
		return
	}
	g.Revoked = true
	node.record("revoked", g.Name, "")
	node.state.Pending = slices.DeleteFunc(node.state.Pending, func(m protocol.Message) bool { return m.From.Enrollment == g.Key || m.Destination.Enrollment == g.Key })
	for _, d := range slices.Clone(node.state.Devices) {
		if d.Enrollment == g.Key {
			node.remove(&node.state, d.ID)
		}
	}
}

// Both ends must explicitly trust the other. Only public records for the
// original set of hubs travel with greetings. A revocation always wins.
func (node *Node) grantsFor(id string) []enrollment.Grant {
	d := node.active(id)
	if d == nil || !d.Hub {
		return nil
	}
	var out []enrollment.Grant
	for _, g := range node.state.Grants {
		if slices.Contains(g.Hubs, id) {
			out = append(out, g)
		}
	}
	return out
}

func (node *Node) mergeGrants(id string, incoming []enrollment.Grant) {
	d := node.active(id)
	if d == nil || !d.Hub {
		return
	}
	changed := false
	for _, g := range incoming {
		if !g.Valid() || !slices.Contains(g.Hubs, node.id) || !slices.Contains(g.Hubs, id) {
			continue
		}
		existing := node.state.grant(g.Key)
		if existing == nil {
			// Only the issuing hub can introduce a new verifier. Any member
			// hub can relay a revocation, including before its grant arrives.
			if !g.Revoked && g.Hubs[0] != id {
				continue
			}
			revoked := g.Revoked
			g.Revoked = false
			node.state.Grants = append(node.state.Grants, g)
			if revoked {
				node.revokeGrant(node.state.grant(g.Key))
			} else {
				node.record("synchronized", g.Name, id)
			}
			changed = true
		} else if !existing.Revoked && g.Revoked && slices.Contains(existing.Hubs, id) {
			node.revokeGrant(existing)
			changed = true
		}
	}
	if changed {
		node.save()
	}
}

func (node *Node) enroll(id string, r protocol.CloudRequest) (protocol.PairAnswer, error) {
	var answer protocol.PairAnswer
	err := node.admit(func(s *state) error {
		g := s.grant(r.Proof.Key)
		now := node.now()
		if g == nil || !g.Accepts(node.id, id, r.Proof, now) || slices.Contains(s.Removed, id) || id == node.id {
			// Bound the disk work caused by unauthenticated requests. Only the
			// transport identity and local environment name enter the history.
			if now.Sub(node.lastRefusal) >= time.Minute && deviceID.MatchString(id) {
				node.lastRefusal = now
				node.record(refusedAction, node.environment(r.Proof.Key), id)
				node.save()
			}
			return errCloud
		}
		answer = protocol.PairAnswer{Name: node.device, Reusable: true}
		if d := s.device(withID(id)); d != nil {
			if d.Enrollment != g.Key || !d.Temporary || d.expired(now) || !d.Expires.Equal(r.Proof.Expires()) {
				return errCloud
			}
			d.LastSeen = now
			return nil
		}
		node.addCloudDevice(id, cloudName+id[:cloudNameLength], usable(r.Route), g.Key, r.Proof.Expires(), true)
		node.record("enrolled", g.Name, id)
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
	if !slices.ContainsFunc(node.devices(), func(d Device) bool { return d.expired(now) }) {
		return
	}
	node.change(func(s *state) error {
		for _, d := range slices.Clone(s.Devices) {
			if d.expired(now) {
				node.record("expired", node.environment(d.Enrollment), d.ID)
				node.forget(s, d.ID)
			}
		}
		return nil
	})
}

func (node *Node) joinHubs(ctx context.Context) {
	t := node.ticket
	now := node.now()
	if !now.Before(t.Proof.Expires()) || now.Sub(node.lastJoinTry) < joinRetryInterval {
		return
	}
	node.lastJoinTry = now
	id, err := node.startNetwork()
	if err != nil || id != t.Device {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, joinTimeout)
	defer cancel()
	request := protocol.CloudRequest{Proof: t.Proof, Route: node.route()}
	var group sync.WaitGroup
	for _, hub := range t.Grant.Hubs {
		node.mutex.Lock()
		removed := slices.Contains(node.state.Removed, hub)
		node.mutex.Unlock()
		if removed || node.isConnected(hub) {
			continue
		}
		group.Go(func() {
			route := usable(protocol.Route{Relay: t.Relay, Addresses: t.Addresses[hub]})
			answer, err := node.peer(Device{ID: hub, Route: route}).Enroll(ctx, request)
			if err != nil {
				return
			}
			node.admit(func(s *state) error {
				if slices.Contains(s.Removed, hub) || !node.now().Before(t.Proof.Expires()) {
					return errCloud
				}
				if s.device(withID(hub)) == nil {
					node.addCloudDevice(hub, answer.Name, route, t.Grant.Key, t.Proof.Expires(), false)
					node.record("joined", t.Grant.Name, hub)
				}
				return nil
			})
		})
	}
	group.Wait()
}
