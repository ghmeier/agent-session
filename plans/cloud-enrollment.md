# Cloud enrollment through personal hubs

## Outcome

Configure each cloud environment once. Its sessions can start with every personal device
asleep, join automatically when any configured hub wakes, and use the existing messaging,
discovery and reply behavior. Cloud membership conveys no authority to enroll new devices.
The transport relay still only provides connectivity.

## Delivery order and acceptance criteria

1. **Separate setup from runtime.** Create a named credential once on a personal hub.
   Return its signing seed only once and persist only its public verifier on the hub.
   Trusted, per-instance setup creates a fresh iroh identity and signs a short-lived
   proof for that exact identity. Setup works offline. No enrollment seed in runtime state, logs,
   arguments or peer messages. Reject pre-existing identities and malformed setup data.
2. **Enforce admission on the hub.** Match the proof to the authenticated iroh peer,
   environment and allowed hub. Check a fixed 24-hour deadline on admission and use.
   Replaying a proof cannot move the deadline. Remove expired peers and queued traffic.
   Keep ten-minute personal invitations separate from cloud enrollment.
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
   and a real connector test. Verify setup and recovery on the actual provider.

## Operational constraints

Run [trusted setup](../README.md#cloud-sessions) on each fresh machine. Keep
`ASE_ENROLL` out of agent environments and logs. A cached snapshot containing
a device key clones that identity.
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

## Provider findings

Claude Code cloud environments have no setup boundary that this flow can use. A setup script cannot
read the environment's variables, while the running agent can. The result of a setup script is
cached unless it uses a network secret, so a bootstrapped identity would be cloned. A network secret
is only added to HTTPS requests, and the proxy adds it to the agent's requests too. Other
providers have not been checked.

There, the node enrolls at its first start with the credential in `ASE_JOIN`. This is a deliberate
exception to keeping the credential from agents, chosen over running a signing service. A
compromised agent can leak the credential or enroll more machines until it is revoked. Membership
is still bounded to 24 hours, revocable by environment and unable to invite. Restarts never renew
a proof, and a machine that already has an identity is not enrolled.

## Follow-up work

Measure the available per-instance setup and refresh hooks on each cloud provider.
Add provider-backed renewal only where it can independently verify continued authorization.
Evaluate a maximum age for disconnected hub policy, trading offline availability for a
tighter revocation bound. Tailscale only gives a machine a path to its hubs. Being on the tailnet is not enrollment.

## Rollout checklist

- Designate trusted devices on both ends. Check that every hub lists the
  environment before disconnecting the issuer.
- Use a test environment to check the provider's secret lifetime and cache
  behavior. Confirm a fresh device ID per machine and no enrollment secret in
  the running agent's environment.
- Exercise the actual relay while one hub is asleep. Check that both cloud
  sessions can send and reply through the other hub.
- Revoke the test credential, reconnect the sleeping hub and verify that each
  hub removes its test memberships. Check the local history with
  `ase device events` and confirm that unrelated environments stay connected.
