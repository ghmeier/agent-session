---
type: plan
status: completed
created: 2026-12-23
next_step: None. Cloud sessions reaching each other is plan/devices/reaching-through-a-shared-device.md.
updated: 2026-12-23
---
# Automatic pairing for cloud sessions

Follows step 3 of [[plan/devices/connecting-devices.md]].

## Goal

A new cloud session is paired with the user's computer before its first prompt, without anyone copying a code. The
operator agent sees it, and it can write to the operator agent.

## Approach

- `ase device invite --reusable` prints a code that works until it is revoked, for any number of devices.
  `ase device revoke` ends it and unpairs every device that joined with it.
- A device that joined with it is temporary: it is forgotten once it has not been seen for 7 days, which is as long as
  messages are kept.
- When `ASE_JOIN` holds a code and the node is not paired with that device, the node joins by itself, and tries again
  while the other device is asleep.
- The cloud environment's setup script installs `ase` and the plugin. It holds no secret. The user adds the code as the
  environment variable `ASE_JOIN` in the environment's settings.

## Where the code is kept

A cloud container starts with nothing of its own, so it needs some secret from the environment. A network secret cannot
be used: the proxy only adds it to a web request's header, and pairing is not one. That leaves an environment variable,
which every command in those sessions can read. Someone who has it can pair, see the session list, last replies
included, and message sessions. It gives no access to files or a shell.

## Steps

1. The reusable code, revoking it, temporary devices, and joining from `ASE_JOIN`, with tests on two nodes. Done, in #13.
2. A release, then the setup script on the user's environment, with their approval. Done, with v0.1.5 (#14 fixed the
   connector's certificates).
3. A real new cloud session, started by the user or with their approval. Done: it paired by itself.

## Risks

- Whether a plugin installed by the setup script is loaded in the first session. It is: that session was listed on the Mac.
- It depends on iroh's public relay until the user runs one.
