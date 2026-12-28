package node

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ghmeier/agent-session/internal/client"
	"github.com/ghmeier/agent-session/internal/enrollment"
	"github.com/ghmeier/agent-session/internal/protocol"
)

func cloudCode(t *testing.T, hub *client.Client, name string) string {
	t.Helper()
	if err := hub.SetRelay(t.Context(), "https://relay.example.com"); err != nil {
		t.Fatal(err)
	}
	invite, err := hub.CloudInvite(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return invite.Code
}

func cloudMachine(t *testing.T, f *fabric, name, code string) (*Node, *client.Client) {
	t.Helper()
	n, c := f.add(t, name)
	ticket, err := enrollment.Prepare(code, idOf(name), n.now())
	if err != nil {
		t.Fatal(err)
	}
	n.ticket = &ticket
	n.state.Relay = ticket.Relay
	return n, c
}

// shortDirectory leaves out the test's name, which t.TempDir includes, because macOS
// limits the path of a socket to 104 bytes.
func shortDirectory(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp("", "ase")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(directory) })
	return directory
}

func TestCloudAdmissionExpiresEvenWhileConnected(t *testing.T) {
	f := newFabric()
	hub, local := f.add(t, "hub")
	code := cloudCode(t, local, "codex")
	cloud, remote := cloudMachine(t, f, "worker", code)
	maintain(t, cloud, hub)
	id := cloud.ticket.Device
	peer := connect(t, hub.PeerHandler(id))
	request := protocol.CloudRequest{Proof: cloud.ticket.Proof}
	if _, err := connect(t, hub.PeerHandler(idOf("other"))).Enroll(t.Context(), request); err == nil {
		t.Fatal("admitted another transport identity")
	}
	if _, err := remote.Invite(t.Context(), protocol.InviteRequest{}); err == nil {
		t.Fatal("cloud could invite")
	}
	if err := local.TrustHub(t.Context(), nameAfterJoining("worker")); err == nil {
		t.Fatal("temporary hub")
	}
	status, err := peer.Greet(t.Context(), protocol.Greeting{})
	if err != nil || len(status.Grants) != 0 {
		t.Fatalf("cloud greeting: %v, grants %v", err, status.Grants)
	}
	if _, err := peer.Send(t.Context(), protocol.Message{ID: "m", Target: "later", From: protocol.Sender{DeviceID: idOf("other")}}); err == nil {
		t.Fatal("cloud introduced an origin")
	}
	send(t, peer, protocol.Message{ID: "m", Target: "@box", Text: "test"})
	deadline := request.Proof.Expires()
	hub.now = func() time.Time { return deadline.Add(-time.Second) }
	if _, err := peer.Enroll(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if len(inbox(t, local, "@box")) != 1 {
		t.Fatal("early expiry")
	}
	hub.now = func() time.Time { return deadline }
	if _, err := peer.Greet(t.Context(), protocol.Greeting{}); err == nil {
		t.Fatal("expired greeting")
	}
	if _, err := peer.Send(t.Context(), protocol.Message{ID: "x", Target: "@box"}); err == nil {
		t.Fatal("expired message")
	}
	if _, err := peer.Enroll(t.Context(), request); err == nil {
		t.Fatal("replay extended membership")
	}
	if len(inbox(t, local, "@box")) != 0 {
		t.Fatal("expired message was delivered")
	}
	maintain(t, hub)
	if len(hub.devices()) != 0 || len(hub.state.Pending) != 0 {
		t.Fatal("expired membership or message left behind")
	}
}

func TestCloudWaitsForAnyHubAndRevocationsSurviveRestart(t *testing.T) {
	f := newFabric()
	a, first := f.add(t, "a")
	b, second := f.add(t, "b")
	joinDevices(t, first, second)
	if err := first.TrustHub(t.Context(), "b"); err != nil {
		t.Fatal(err)
	}
	code := cloudCode(t, first, "codex")
	maintain(t, b)
	if len(b.state.Grants) != 0 {
		t.Fatal("unilateral trust enabled admission")
	}
	if err := second.TrustHub(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	otherCode := cloudCode(t, first, "ci")
	maintain(t, b)
	if len(b.state.Grants) != 2 {
		t.Fatal("missing synchronized environments")
	}
	snapshot := slices.Clone(a.state.Grants)
	if _, err := first.CloudInvite(t.Context(), "codex"); err == nil {
		t.Fatal("reprinted or replaced credential")
	}
	f.asleep.Store(idOf("a"), true)
	f.asleep.Store(idOf("b"), true)
	c, cloud := cloudMachine(t, f, "c", code)
	register(t, cloud, "worker", "issue-92")
	maintain(t, c)
	if len(c.devices()) != 0 {
		t.Fatal("joined a sleeping hub")
	}
	f.asleep.Delete(idOf("b"))
	c.lastJoinTry = time.Time{}
	other, otherLocal := cloudMachine(t, f, "other", otherCode)
	maintain(t, c, other, b, c, other)
	if _, ok := sessionsOn(t, second)["worker"]; !ok {
		t.Fatal("secondary could not admit session")
	}
	if len(c.devices()) != 1 {
		t.Fatal("unexpected hubs")
	}
	f.asleep.Delete(idOf("a"))
	c.lastJoinTry = time.Time{}
	other.lastJoinTry = time.Time{}
	maintain(t, c, other, a, c, other)
	if len(c.devices()) != 2 {
		t.Fatalf("did not join both hubs: %v", deviceNames(c))
	}
	f.asleep.Store(idOf("b"), true)
	maintain(t, c, other, a, other)
	if len(sessionsOn(t, otherLocal)) != 1 {
		t.Fatal("lost discovery after failover")
	}
	send(t, otherLocal, protocol.Message{Target: "issue-92", Text: "still connected"})
	maintain(t, a)
	if got := receive(t, cloud, "worker"); len(got) != 1 || got[0].Text != "still connected" {
		t.Fatalf("delivery after failover: %+v", got)
	}
	f.asleep.Delete(idOf("b"))
	if err := second.RevokeCloud(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	maintain(t, a, b)
	for _, hub := range []*Node{a, b} {
		if _, ok := hub.nameOf(idOf("c")); ok {
			t.Fatal("revoked session still active")
		}
		if _, ok := hub.nameOf(idOf("other")); !ok {
			t.Fatal("unrelated environment removed")
		}
		if _, err := hub.enroll(idOf("c"), protocol.CloudRequest{Proof: c.ticket.Proof}); err == nil {
			t.Fatal("revoked ticket accepted")
		}
	}
	restored, err := New("b", filepath.Dir(b.path))
	if err != nil {
		t.Fatal(err)
	}
	restored.id = idOf("b")
	restored.mergeGrants(idOf("a"), snapshot)
	if !restored.state.grant(c.ticket.Proof.Key).Revoked {
		t.Fatal("stale update resurrected grant")
	}
	newCode := cloudCode(t, first, "codex")
	if newCode == code {
		t.Fatal("credential reused")
	}
	maintain(t, b)
	if !b.state.grant(c.ticket.Proof.Key).Revoked {
		t.Fatal("name reuse revived revoked key")
	}
}

func TestBootstrapProducesFreshIdentityWithoutSetupSecret(t *testing.T) {
	_, code, err := enrollment.Issue("codex", enrollment.Places{Relay: "https://relay.example.com"}, []string{idOf("hub")})
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(shortDirectory(t), "state")
	if err := Bootstrap(directory, code); err != nil {
		t.Fatal(err)
	}
	if err := Bootstrap(directory, code); err == nil {
		t.Fatal("accepted cached state")
	}
	for _, file := range []string{"device.key", ticketFile} {
		path := filepath.Join(directory, file)
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("insecure permissions", err)
		}
	}
	data, err := os.ReadFile(filepath.Join(directory, ticketFile))
	if err != nil || strings.Contains(string(data), code) || strings.Contains(string(data), "Seed") {
		t.Fatal("bad ticket", err)
	}
	n, err := New("cloud", directory)
	if err != nil || n.ticket == nil {
		t.Fatal("ticket not loaded", err)
	}
	if _, err := findLinkProgram(); err != nil {
		t.Skip(err)
	}
	id, err := n.startNetworkWith("")
	if err != nil {
		t.Fatal(err)
	}
	defer n.network.Stop()
	if id != n.ticket.Device {
		t.Fatal("ase-link identity differs from setup proof")
	}
}

type addressedNetwork struct {
	network
	addresses []string
	reaches   string
}

func (network addressedNetwork) Addresses() []string { return network.addresses }

func (network addressedNetwork) Dial(ctx context.Context, device string, route protocol.Route) (net.Conn, error) {
	if network.reaches != "" && !slices.Equal(route.Addresses, []string{network.reaches}) {
		return nil, errors.New("no route")
	}
	return network.network.Dial(ctx, device, route)
}

func TestCloudMachineJoinsAtTheHubsTailnetAddressWithoutARelay(t *testing.T) {
	const tailnetAddress = "100.101.102.103:4567"
	f := newFabric()
	hub, local := f.add(t, "hub")
	if _, err := local.CloudInvite(t.Context(), "codex"); err == nil {
		t.Fatal("issued a credential that cannot reach the hub")
	}
	hub.network = addressedNetwork{network: hub.network, addresses: []string{"192.168.0.2:4567", tailnetAddress}}

	invite, err := local.CloudInvite(t.Context(), "codex")
	if err != nil {
		t.Fatal(err)
	}
	if err := Bootstrap(filepath.Join(shortDirectory(t), "state"), invite.Code); err != nil {
		t.Fatal(err)
	}
	cloud, _ := cloudMachine(t, f, "worker", invite.Code)
	cloud.network = addressedNetwork{network: cloud.network, reaches: tailnetAddress}
	maintain(t, cloud)

	if _, joined := hub.nameOf(cloud.ticket.Device); !joined {
		t.Fatal("the cloud machine did not join")
	}
}

func TestOnlyVerifierPersistsOnHub(t *testing.T) {
	f := newFabric()
	hub, local := f.add(t, "hub")
	code := cloudCode(t, local, "codex")
	data, err := os.ReadFile(hub.path)
	if err != nil || strings.Contains(string(data), code) || strings.Contains(string(data), "Seed") {
		t.Fatal("bad hub state", err)
	}
	var saved state
	if json.Unmarshal(data, &saved) != nil || len(saved.Grants) != 1 || !saved.Grants[0].Valid() {
		t.Fatal("missing verifier")
	}
}

func TestNamedAndUnnamedCredentialsRevokeIndependently(t *testing.T) {
	f := newFabric()
	hub, local := f.add(t, "hub")
	unnamed, _ := f.add(t, "unnamed")
	unnamed.standingCode = inviteReusably(t, local)
	current, _ := cloudMachine(t, f, "current", cloudCode(t, local, "codex"))
	maintain(t, unnamed, current, hub)
	if err := local.Revoke(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := hub.nameOf(idOf("unnamed")); ok {
		t.Fatal("unnamed still enrolled")
	}
	if _, ok := hub.nameOf(idOf("current")); !ok {
		t.Fatal("unnamed revoke removed a named membership")
	}
	unnamed.standingCode = inviteReusably(t, local)
	unnamed.lastJoinTry = time.Time{}
	maintain(t, unnamed)
	unnamed.lastJoinTry = time.Time{}
	maintain(t, unnamed)
	if err := local.RevokeCloud(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	if _, ok := hub.nameOf(idOf("unnamed")); !ok {
		t.Fatal("named revoke removed unnamed device")
	}
	if _, ok := hub.nameOf(idOf("current")); ok {
		t.Fatal("named enrollment still active")
	}
}

func TestCloudAdmissionOverRealConnector(t *testing.T) {
	if _, err := findLinkProgram(); err != nil {
		t.Skip(err)
	}
	// Direct addresses exercise the authenticated transport without contacting a relay.
	start := func(dir string) *Node {
		t.Helper()
		n, err := New("machine", dir)
		if err != nil {
			t.Fatal(err)
		}
		peers, err := n.servePeers(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { peers.Close(); n.network.Stop() })
		if _, err = n.startNetworkWith(""); err != nil {
			t.Fatal(err)
		}
		return n
	}
	dir := shortDirectory(t)
	hub := start(dir)
	grant, code, err := enrollment.Issue("codex", enrollment.Places{Relay: "https://relay.example.com"}, []string{hub.id})
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.change(func(s *state) error { s.Grants = []enrollment.Grant{grant}; return nil }); err != nil {
		t.Fatal(err)
	}
	cloudDir := filepath.Join(dir, "cloud")
	if err := Bootstrap(cloudDir, code); err != nil {
		t.Fatal(err)
	}
	cloud := start(cloudDir)
	peer := cloud.peer(Device{ID: hub.id, Route: hub.route()})
	ctx, cancel := context.WithTimeout(t.Context(), joinTimeout)
	defer cancel()
	if _, err := peer.Enroll(ctx, protocol.CloudRequest{Proof: cloud.ticket.Proof}); err != nil {
		t.Fatal(err)
	}
	if _, ok := hub.nameOf(cloud.ticket.Device); !ok {
		t.Fatal("connector did not authenticate setup identity")
	}
	if err := hub.revokeCloud("codex"); err != nil {
		t.Fatal(err)
	}
	if _, ok := hub.nameOf(cloud.ticket.Device); ok {
		t.Fatal("revoked identity still paired")
	}
}

func TestAdmissionFailsClosedWhenStateCannotBeSaved(t *testing.T) {
	f := newFabric()
	hub, local := f.add(t, "hub")
	cloud, _ := cloudMachine(t, f, "cloud", cloudCode(t, local, "codex"))
	hub.path = filepath.Join(t.TempDir(), "missing", "state.json")
	if _, err := hub.enroll(cloud.ticket.Device, protocol.CloudRequest{Proof: cloud.ticket.Proof}); err == nil {
		t.Fatal("admitted a device without a durable record")
	}
	if _, ok := hub.nameOf(cloud.ticket.Device); ok {
		t.Fatal("device retained access after failed admission")
	}
}

func TestRevocationIsSavedAfterStorageRecovers(t *testing.T) {
	f := newFabric()
	hub, local := f.add(t, "hub")
	cloud, _ := cloudMachine(t, f, "worker", cloudCode(t, local, "codex"))
	maintain(t, cloud, hub)
	path := hub.path
	hub.path = filepath.Join(t.TempDir(), "missing", "state.json")
	if err := local.RevokeCloud(t.Context(), "codex"); err == nil {
		t.Fatal("revocation reported durable while storage unavailable")
	}
	if _, ok := hub.nameOf(cloud.ticket.Device); ok {
		t.Fatal("failed write restored revoked device")
	}
	hub.path = path
	maintain(t, hub)
	restored, err := New("hub", filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if g := restored.state.grant(cloud.ticket.Grant.Key); g == nil || !g.Revoked {
		t.Fatal("lost revocation on restart")
	}
}

func TestRevocationBeforeInitialSyncWins(t *testing.T) {
	f := newFabric()
	issuer, first := f.add(t, "issuer")
	secondary, second := f.add(t, "secondary")
	joinDevices(t, first, second)
	if err := first.TrustHub(t.Context(), "secondary"); err != nil {
		t.Fatal(err)
	}
	if err := second.TrustHub(t.Context(), "issuer"); err != nil {
		t.Fatal(err)
	}
	code := cloudCode(t, first, "codex")
	old := slices.Clone(issuer.state.Grants)
	if err := first.RevokeCloud(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	maintain(t, secondary)
	secondary.mergeGrants(issuer.id, old)
	cloud, _ := cloudMachine(t, f, "cloud", code)
	if _, err := secondary.enroll(cloud.ticket.Device, protocol.CloudRequest{Proof: cloud.ticket.Proof}); err == nil {
		t.Fatal("a delayed initial grant superseded revocation")
	}
}

func TestOrdinaryPeerCannotAuthorizeCloudEnrollment(t *testing.T) {
	f := newFabric()
	hub, local := f.add(t, "hub")
	peer, remote := f.add(t, "personal")
	joinDevices(t, local, remote)
	if err := remote.TrustHub(t.Context(), "hub"); err != nil {
		t.Fatal(err)
	}
	code := cloudCode(t, remote, "codex")
	maintain(t, hub)
	if len(hub.state.Grants) != 0 {
		t.Fatal("untrusted peer installed a verifier")
	}
	cloud, _ := cloudMachine(t, f, "cloud", code)
	if _, err := hub.enroll(cloud.ticket.Device, protocol.CloudRequest{Proof: cloud.ticket.Proof}); err == nil {
		t.Fatal("a paired peer granted membership without mutual hub designation")
	}
	if _, err := connect(t, hub.PeerHandler(peer.id)).CloudInvite(t.Context(), "ci"); err == nil {
		t.Fatal("peer used local enrollment administration")
	}
}

func TestRefusalsDoNotPushOutTheRevocation(t *testing.T) {
	f := newFabric()
	hub, local := f.add(t, "hub")
	cloud, _ := cloudMachine(t, f, "worker", cloudCode(t, local, "codex"))
	clock := time.Now()
	hub.now = func() time.Time { return clock }
	cloud.now = hub.now
	maintain(t, cloud, hub)
	if err := local.RevokeCloud(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	for range 2 * eventLimit {
		clock = clock.Add(joinRetryInterval)
		maintain(t, cloud)
	}
	recorded := map[string]int{}
	for _, e := range hub.state.Events {
		recorded[e.Action]++
	}
	if recorded["enrolled"] != 1 || recorded["revoked"] != 1 || recorded[refusedAction] != refusalLimit {
		t.Fatalf("history after repeated refusals: %v", recorded)
	}
	if last := hub.state.Events[len(hub.state.Events)-1]; !last.At.Equal(clock.UTC()) {
		t.Fatal("the latest refusal was dropped")
	}
}
