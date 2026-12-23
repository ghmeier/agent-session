---
title: Reaching devices through a shared one
tags: []
created: 2026-12-23
updated: 2026-12-23
status: active
next_step: Merge of pull request 15, then the output of who and device and the README on the branch reach-through-shared-device, then the pull request.
---
# Reaching devices through a shared one

Follows [[plan/devices/automatic-cloud-pairing.md]].

## Goal

Two cloud sessions that are both paired with the user's computer find and message each other the same way as sessions on
one device. Nobody pairs them with each other. It works while the computer is awake.

## Why

A cloud session pairs only with the device whose code it has. On 2026-12-23 two of them were connected to the same Mac.
The Mac listed both, and neither could see the other.

## Approach

The names below are a proposal. The behavior is what matters.

- **Sharing.** The answer to a greeting also lists the other devices that are connected to the answering node: id, name,
  sessions, and open mailboxes. Working directories and process ids stay out of it, as today.
- **One hop.** A node only passes on what it knows from a direct greeting, never what another device passed on. That
  rules out loops and stale copies.
- **A direct connection wins.** A device that is also paired directly is used directly, and is listed once. A node leaves
  itself out of what it is told.
- **Names.** Every cloud container calls itself `vm`, so a shared name can equal the own name or that of a paired device.
  It then gets a number, as in pairing. `ase device` says through which device each one is reached.
- **Sending.** The sender keeps the message until the shared device confirms it, and that device keeps it until the
  recipient's does. Today `forward` skips every message that came from another device. It has to pass on exactly those
  addressed to another paired device. The id of a message stays the same on the way, so a repeated delivery is ignored.
- **Answers.** The recipient sees the original sender and the device it came through, and `ase reply` goes back the same
  way, to sessions and to mailboxes.
- **Older versions.** A device with an older `ase` keeps working and does not see the others.

## Trust

- Every paired device can see the sessions of the others, last replies included, and message them. This is new. The user
  accepts it, because the code is kept private. The README says only that, in one short line, and no more warnings.
- The recipient has to trust the shared device about who sent a message. A device may name another origin only for a
  message it passes on, and the message shows both. The shared device sets the origin from the connection, and never
  takes it from the sender.
- A message from another session is still not the user's approval.
- Removing a device, or revoking the reusable code, also ends sharing, and drops messages that wait to or from it.

## Steps

1. **Share** sessions and mailboxes one hop, with names, `ase who`, and `ase device`.
2. **Pass on messages** and answers, waiting for a device that sleeps, and dropping them after removal.
3. **README**, then a pull request for all three steps.
4. **Try it** with two real cloud sessions after a release. Both have to be reached only through the computer.

## Tests

With three nodes, of which two are paired only with the third:

- They list each other, and a message and its answer arrive once.
- A message waits while the shared device or the recipient is away, and arrives after it returns.
- Nothing is passed on over two hops.
- A device cannot claim another origin for its own message.
- After removal or revoking, nothing is shared or passed on.

Nodes on one machine can connect directly, so for a check with the real connector make sure that they do not.

## Not in scope

- Reaching a cloud session while the computer sleeps.
- Cloud sessions that pair with each other directly.
- A relay of our own.
