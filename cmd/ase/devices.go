package main

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	nodeserver "github.com/ghmeier/agent-session/internal/node"
	"github.com/ghmeier/agent-session/internal/protocol"
)

func (ase program) device(ctx context.Context, arguments []string) error {
	switch {
	case len(arguments) == 0:
		return ase.listDevices(ctx)
	case len(arguments) == 4 && slices.Equal(arguments[:3], []string{"invite", "--reusable", "--name"}):
		invitation, err := ase.node.CloudInvite(ctx, arguments[3])
		if err != nil {
			return err
		}
		fmt.Fprintf(ase.output, "%s\n\nThis is for machines that start fresh each time. To pair a computer that you keep, use ase device invite.\n\n"+
			"Save this once as a setup-only %s secret. Keep it out of agent environments and cached images.\n"+
			"Only if the provider has no setup-only secrets, as in Claude Code cloud environments, save it as the variable %s instead.\n",
			invitation.Code, nodeserver.SetupSecret, nodeserver.JoinVariable)
		return nil
	case len(arguments) == 2 && arguments[0] == "hub":
		if err := ase.node.TrustHub(ctx, arguments[1]); err != nil {
			return err
		}
		fmt.Fprintln(ase.output, "Trusted as a hub. Configure the other device to trust this one too.")
		return nil
	case len(arguments) == 2 && arguments[0] == "revoke":
		if err := ase.node.RevokeCloud(ctx, arguments[1]); err != nil {
			return err
		}
		fmt.Fprintln(ase.output, "Revoked here. Other hubs apply the change when they synchronize.")
		return nil
	case slices.Equal(arguments, []string{"events"}):
		list, err := ase.node.Devices(ctx)
		if err != nil {
			return err
		}
		for _, event := range list.Events {
			fmt.Fprintf(ase.output, "%s  %s  %s  %s\n", event.At.Format(time.RFC3339), event.Action, event.Environment, event.Device)
		}
		return nil
	case slices.Equal(arguments, []string{"invite", "--reusable"}):
		invitation, err := ase.node.Invite(ctx, protocol.InviteRequest{Reusable: true})
		if err != nil {
			return err
		}
		fmt.Fprintf(ase.output, "%s\n\nAnyone with this code can pair until you run ase device revoke, so keep it like a password.\n", invitation.Code)
		return nil
	case len(arguments) == 1 && arguments[0] == "revoke":
		if err := ase.node.Revoke(ctx); err != nil {
			return err
		}
		fmt.Fprintln(ase.output, "The reusable code no longer works, and the devices that joined with it are unpaired.")
		return nil
	case len(arguments) == 1 && arguments[0] == "invite":
		invitation, err := ase.node.Invite(ctx, protocol.InviteRequest{})
		if err != nil {
			return err
		}
		fmt.Fprintf(ase.output, "On the other device, within 10 minutes, run:\n\n  ase device join %s\n\nIt can then see and message the sessions here, and the other way around.\n", invitation.Code)
		return nil
	case len(arguments) == 2 && arguments[0] == "join":
		joined, err := ase.node.Join(ctx, arguments[1])
		if err != nil {
			return err
		}
		fmt.Fprintf(ase.output, "Paired with %s.\n", joined.Name)
		return nil
	case len(arguments) == 2 && arguments[0] == "remove":
		if err := ase.node.RemoveDevice(ctx, arguments[1]); err != nil {
			return err
		}
		fmt.Fprintf(ase.output, "Removed %s.\n", arguments[1])
		return nil
	case len(arguments) == 2 && arguments[0] == "relay":
		relay := arguments[1]
		if relay == "off" {
			relay = ""
		}
		if err := ase.node.SetRelay(ctx, relay); err != nil {
			return err
		}
		if relay == "" {
			fmt.Fprintln(ase.output, "The relay is off. Devices connect on the same network or tailnet only.")
			return nil
		}
		fmt.Fprintf(ase.output, "The relay is %s. Devices that you invite from now on use it too.\n", withoutToken(relay))
		return nil
	}
	return misused("device", fmt.Sprintf("device does not take %q", strings.Join(arguments, " ")))
}

func (ase program) listDevices(ctx context.Context) error {
	list, err := ase.node.Devices(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(ase.output, "This device: %s\nRelay: %s\n", list.Name, cmp.Or(withoutToken(list.Relay), "none, so devices connect on the same network or tailnet only"))
	if list.Problem != "" {
		fmt.Fprintln(ase.output, list.Problem)
	}
	if len(list.Environments) > 0 {
		fmt.Fprintln(ase.output, "Cloud environments:", strings.Join(describeEnvironments(list), ", "))
	}
	if len(list.Devices) == 0 {
		fmt.Fprintln(ase.output, "\nNo devices are paired. ase device invite prints a code to pair one.")
		return nil
	}
	var away []string
	table := tabwriter.NewWriter(ase.output, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "\nDEVICE\tSTATUS\tPAIRED WITH")
	for _, paired := range list.Devices {
		if paired.Temporary && !paired.Reachable && paired.Environment == "" {
			away = append(away, paired.Name)
			continue
		}
		fmt.Fprintf(table, "%s\t%s\t%s\n", paired.Name, reachability(paired), pairing(paired))
	}
	if len(away) < len(list.Devices) {
		if err := table.Flush(); err != nil {
			return err
		}
	}
	if len(away) > 0 {
		fmt.Fprintf(ase.output, "\nNot connected, joined with the reusable code: %s\nThey are forgotten after 7 days without contact.\n", strings.Join(away, ", "))
	}
	return nil
}

func describeEnvironments(list protocol.DeviceList) []string {
	unjoined := map[string]bool{}
	for _, event := range list.Events {
		switch event.Action {
		case "created", "synchronized":
			unjoined[event.Environment] = true
		case "enrolled":
			unjoined[event.Environment] = false
		}
	}
	var described []string
	for _, name := range list.Environments {
		if unjoined[name] {
			name += " (no machine has joined yet)"
		}
		described = append(described, name)
	}
	return described
}

func reachability(device protocol.Device) string {
	if device.Reachable {
		return "connected"
	}
	return "away; messages wait for it"
}

func pairing(device protocol.Device) string {
	if device.Hub {
		return "trusted hub"
	}
	if device.Environment != "" {
		return device.Environment + " until " + device.Expires.UTC().Format(time.RFC3339)
	}
	if device.Through != "" {
		return "reached through " + device.Through
	}
	if device.Reusable || device.Temporary {
		return "the reusable code"
	}
	return "a one-time code"
}

func withoutToken(relay string) string {
	address, err := url.Parse(relay)
	if err != nil {
		return ""
	}
	address.User = nil
	return address.String()
}
