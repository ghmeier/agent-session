# Cloud enrollment through personal hubs

## Outcome

Configure each cloud environment once. Its sessions can start with every personal device
asleep, join automatically when any configured hub wakes, and use the existing messaging,
discovery and reply behavior. A session may collaborate but cannot authorize new members.
The transport relay still only provides connectivity.

## Delivery order and acceptance criteria

1. **Separate setup from runtime.** Create a named credential once on a personal hub.
   Return its signing seed only once and persist only its public verifier on the hub.
   Trusted, per-instance setup creates a fresh iroh identity and signs a short-lived
   proof for that exact identity. Setup works offline. No seed in runtime state, logs,
   arguments or peer messages. Reject pre-existing identities and malformed setup data.
2. **Enforce admission on the hub.** Match the proof to the authenticated iroh peer,
   environment and allowed hub. Check a fixed 24-hour deadline on admission and use.
   Replaying a proof cannot move the deadline. Remove expired peers and queued traffic.
   Keep the existing ten-minute personal invitation and legacy cloud code separate.
   Treat cloud peers as leaves. They can communicate via a hub but cannot introduce
   additional peers. Preserve the agent hooks and the normal send/reply workflow.
3. **Add redundant hubs.** Pair personal devices once and explicitly designate one
   another as hubs. Replicate public enrollment records only between these devices.
   Freeze the hub list when issuing a credential. Cloud sessions try every listed hub,
   prefer a working route and retry in the background. Never infer hub authority from
   a name, a forwarded identity, or a peer's own claim.
4. **Support recovery.** Revoke by environment, retain revocation records across
   restarts and let revocation win over older grants. Scope revocation to the credential
   generation so reissuing a name cannot revive an old proof. Show active membership,
   deadlines, and bounded security events without message bodies or credentials.
5. **Verify and roll out.** Exercise proof binding, time boundaries, repeated delivery,
   sleeping hubs, partitions, stale updates, selective revocation, state recovery and
   ordinary collaboration in the Go test network. Run the race suite, vet, formatting
   and a real connector test. Document migration before switching production environments.

## Operational constraints

The trusted setup process must run once per fresh, uncached machine with a secret
unavailable to agent code. A cached snapshot containing a device key clones that identity.
Do not use this flow on a provider without an isolated per-instance setup boundary.
The credential also carries relay connection information. The live device still needs the
relay token, which does not grant membership. Rotate relay credentials separately.

A live session can use its existing permissions, including sending instructions to other
agents. Prose and sender names are not authorization controls. Compromising trusted setup,
a personal hub, or an agent with access to its administration interface remains serious.

A disconnected hub cannot see a new revocation until it reconnects. For urgent containment
revoke on each reachable hub and isolate stale hubs until synchronized. A fixed proof
deadline bounds reuse of a copied device key, but a stolen setup credential can mint new
proofs while a disconnected hub trusts it. Automatic renewal beyond the deadline requires
fresh evidence from trusted setup or provider workload identity. Never renew on heartbeats.

## Follow-up work

Measure the available per-instance setup and refresh hooks on each cloud provider.
Add provider-backed renewal only where it can independently verify continued authorization.
Evaluate a maximum age for disconnected hub policy, trading offline availability for a
tighter revocation bound. Keep optional Tailscale transport separate from enrollment.

## Implementation status

The local `cloud-enrollment` branch implements steps 1–4 and the local checks in step 5.
It leaves the legacy flow available for migration. A named invitation uses `ASE_ENROLL`
and a fixed 24-hour proof. The signing seed is printed only at issuance. Initial
synchronization requires the issuing hub and each other hub to be online together.
The event list retains 128 records and samples refused enrollments once per minute.

Local verification used Go 1.26.6, the published Linux amd64 `ase-link` 0.2.2 connector,
and a child process reaper for the existing setup timeout test in this container.
Formatting, vet, the full Go race suite, a CLI smoke test and direct iroh enrollment
passed. Multi-hub failover used the in-process network simulator.

Before production rollout, test the actual provider's secret lifetime and cache
behavior, a real relay and a disconnected hub. Confirm a fresh device ID per machine
and that each hub reports the environment before disconnecting the issuer. Revoke
the test credential and confirm its removal on every hub. No live deployment, provider
configuration, or release is part of this branch.
