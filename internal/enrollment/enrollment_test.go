package enrollment

import (
	"strings"
	"testing"
	"time"
)

func TestProofIsBoundToDeviceHubAndDeadline(t *testing.T) {
	now := time.Unix(1777777777, 0)
	hub, cloud, other := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)
	g, code, err := Issue("codex", Places{Relay: "https://relay.example.com"}, []string{hub})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := Prepare(code, cloud, now)
	if err != nil {
		t.Fatal(err)
	}
	proof := ticket.Proof
	if !g.Accepts(hub, cloud, proof, now) || !g.Accepts(hub, cloud, proof, proof.Expires().Add(-time.Nanosecond)) {
		t.Fatal("valid membership refused")
	}
	if g.Accepts(other, cloud, proof, now) || g.Accepts(hub, other, proof, now) || g.Accepts(hub, cloud, proof, proof.Expires()) || g.Accepts(hub, cloud, proof, now.Add(-2*time.Minute)) {
		t.Fatal("wrong hub, device or lifetime accepted")
	}
	changed := proof
	changed.Issued++
	if g.Accepts(hub, cloud, changed, now) {
		t.Fatal("modified deadline accepted")
	}
	g.Revoked = true
	if g.Accepts(hub, cloud, proof, now) {
		t.Fatal("revoked credential accepted")
	}
	if _, err := Prepare("bad code", cloud, now); err == nil {
		t.Fatal("bad setup credential accepted")
	}
}
