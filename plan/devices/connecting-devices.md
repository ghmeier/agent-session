---
title: Connecting devices
status: completed
tags: []
created: 2026-12-23
updated: 2026-12-29
next_step: A relay the user runs, once they want one. Until then it depends on iroh's public relay.
---
# Connecting devices

Steps 4 and 5 of [[plan/sessions/first-version.md]].

## Goal

Pair two devices once. Afterwards sessions on both find and message each other by their work, the same way as on one.

## Approach

- The node keeps its protocol. `ase-link`, a small Rust program that uses iroh, only carries streams between a
  node's socket and another device's key. It has no knowledge of sessions or messages.
- The node starts it once a device is paired or an invitation is open, and passes the key of the calling device with each
  connection. The node decides what that key may do: `pair` with an open invitation, and `greet` and `send` once paired.
- An invitation holds the inviter's key, a secret that works once within 10 minutes, and the relay if one is set.
- A greeting every 5 seconds exchanges session lists. Directories and process ids stay on their device.
- Devices on one network find each other with mDNS. Otherwise they need a relay the user runs, with a shared token.
- No public relay or lookup service is contacted unless the user sets one, and no port is opened on the router.

## Steps

1. **Pairing, removal, same network, relay.** Done, in #2.
2. **Real devices.** Done between a Mac and cloud sessions, through iroh's public relay. Left: with a VPN on, and with a
   relay the user runs.
3. **Cloud sessions.** Done, in [[plan/devices/automatic-cloud-pairing.md]]. The connector uses the proxy and certificates of its surroundings, so a session whose network
   policy allows the relay's host should reach it. Needs a relay to try, and a way to pair a machine that is new each time.

## Risks

- A VPN may block local discovery, depending on its local network setting.
- With several operators (`opr` on two devices) each has its own `@opr` mailbox, and only the one that asked gets the
  answer. Two that act on the same event is still open.
