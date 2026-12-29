package node

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ghmeier/agent-session/internal/protocol"
)

type sharedDevice struct {
	protocol.SharedDevice
	through string
}

func (node *Node) devicesToShareWith(id string) []protocol.SharedDevice {
	if node.ticket != nil {
		return nil
	}
	var shared []protocol.SharedDevice
	for _, device := range node.state.Devices {
		status, connected := node.remote[device.ID]
		if device.expired(node.now()) || device.ID == id || !connected || !status.AcceptsPassedOn {
			continue
		}
		shared = append(shared, protocol.SharedDevice{
			Membership: device.membership(), ID: device.ID, Name: device.Name, Sessions: withoutPlaces(status.Sessions), Mailboxes: status.Mailboxes,
		})
	}
	return shared
}

func withoutPlaces(sessions []protocol.Session) []protocol.Session {
	sessions = slices.Clone(sessions)
	for index := range sessions {
		sessions[index].Directory, sessions[index].ProcessID, sessions[index].ProcessName = "", 0, ""
		sessions[index].SessionFile, sessions[index].TranscriptFile = "", ""
		sessions[index].Questions = nil
	}
	return sessions
}

func (node *Node) sharedDevices() []sharedDevice {
	var devices []sharedDevice
	seen := map[string]bool{}
	for _, paired := range node.state.Devices {
		if paired.expired(node.now()) || paired.Temporary {
			continue
		}
		for _, shared := range node.remote[paired.ID].Shared {
			if seen[shared.ID] || !node.mayComeThroughAnother(shared.ID) || !node.permits(shared.Membership) {
				continue
			}
			seen[shared.ID] = true
			shared.Name = node.sharedName(shared.ID, shared.Name)
			shared.Mailboxes = validMailboxes(shared.Mailboxes)
			shared.Sessions = withoutPlaces(shared.Sessions)
			for index := range shared.Sessions {
				session := &shared.Sessions[index]
				session.Device, session.DeviceID, session.Through = shared.Name, shared.ID, paired.Name
			}
			devices = append(devices, sharedDevice{SharedDevice: shared, through: paired.Name})
		}
	}
	return devices
}

func (node *Node) mayComeThroughAnother(id string) bool {
	return deviceID.MatchString(id) && id != node.id && node.state.device(withID(id)) == nil && !slices.Contains(node.state.Removed, id)
}

// Discovery shows a shared device once, but we can reach it through any
// active peer advertising that ID. A reply's original route can also queue
// messages while the destination is asleep if no live route is known.
func (node *Node) sharedRoute(id, preferred string, tried map[string]bool) (*Device, protocol.Membership) {
	if !node.mayComeThroughAnother(id) {
		return nil, protocol.Membership{}
	}
	var route, fallback *Device
	var membership protocol.Membership
	for i := range node.state.Devices {
		peer := &node.state.Devices[i]
		if peer.Temporary || tried[peer.ID] || node.active(peer.ID) == nil {
			continue
		}
		devices := node.remote[peer.ID].Shared
		index := slices.IndexFunc(devices, func(d protocol.SharedDevice) bool { return d.ID == id })
		if index < 0 {
			if peer.ID == preferred {
				fallback = peer
			}
			continue
		}
		if route == nil || peer.ID == preferred {
			route, membership = peer, devices[index].Membership
		}
	}
	if route != nil {
		return route, membership
	}
	return fallback, protocol.Membership{}
}

func (node *Node) sharedNameOf(id string) (name string, shared bool) {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	for _, device := range node.sharedDevices() {
		if device.ID == id {
			return device.Name, true
		}
	}
	return "", false
}

func (node *Node) sharedName(id, wanted string) string {
	if _, named := node.sharedNames[id]; !named {
		node.sharedNames[id] = node.freeName(wanted)
	}
	return node.sharedNames[id]
}

func (node *Node) freeName(wanted string) string {
	wanted = oneLine(wanted, nameLimit)
	if wanted == "" {
		wanted = "device"
	}
	taken := []string{node.device}
	for _, device := range node.state.Devices {
		taken = append(taken, device.Name)
	}
	for _, name := range node.sharedNames {
		taken = append(taken, name)
	}
	name := wanted
	for number := 2; slices.Contains(taken, name); number++ {
		name = fmt.Sprintf("%s-%d", wanted, number)
	}
	return name
}

func validMailboxes(mailboxes []string) []string {
	return slices.DeleteFunc(slices.Clone(mailboxes), func(mailbox string) bool { return !mailboxName.MatchString(mailbox) })
}

func (node *Node) acceptFromDevice(id string, message protocol.Message) error {
	name, paired := node.nameOf(id)
	if !paired {
		return errNotPaired
	}
	message.Destination = protocol.Membership{}
	message.SentAt, message.ThroughID = node.now(), ""
	origin := message.From
	message.From.Device, message.From.DeviceID, message.From.Through, message.From.ThroughID = name, id, "", ""
	passedOnAlready := origin.DeviceID != "" && origin.DeviceID != id
	if message.DeviceID != "" {
		if _, known := node.nameOf(message.DeviceID); passedOnAlready || !known || message.DeviceID == id {
			return errors.New("this device does not pass that message on")
		}
		if err := node.accept(message); err != nil {
			return err
		}
		select {
		case node.toPassOn <- struct{}{}:
		default:
		}
		return nil
	}
	if passedOnAlready {
		node.mutex.Lock()
		removed := slices.Contains(node.state.Removed, origin.DeviceID)
		via := node.active(id)
		allowed := via != nil && !via.Temporary && node.mayComeThroughAnother(origin.DeviceID)
		if allowed {
			message.From.Device, message.From.DeviceID = node.sharedName(origin.DeviceID, origin.Device), origin.DeviceID
			message.From.Through, message.From.ThroughID = name, id
		}
		node.mutex.Unlock()
		if removed {
			return nil
		}
		if !allowed {
			return errors.New("a message from that device has to come from it directly")
		}
	}
	return node.accept(message)
}

func (node *Node) canAnswer(sender protocol.Sender) bool {
	node.mutex.Lock()
	defer node.mutex.Unlock()
	if !node.permits(sender.Membership) {
		return false
	}
	if sender.DeviceID == "" || node.active(sender.DeviceID) != nil {
		return true
	}
	return node.mayComeThroughAnother(sender.DeviceID) && node.active(sender.ThroughID) != nil
}

func (node *Node) passOnFor(interval time.Duration) {
	ended := time.After(interval)
	for {
		select {
		case <-node.toPassOn:
			node.forward(context.Background())
		case <-ended:
			return
		}
	}
}
