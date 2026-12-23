---
title: Sessions that find and message each other
status: active
tags: [roadmap]
created: 2026-12-23
updated: 2026-12-23
next_step: Try the plugin on a real machine with Claude Code and Codex.
---
# Sessions that find and message each other

Began as a plan in `ghmeier/operator`, the board (`opr`) that this tool will serve.

## Goal

Agent sessions communicate wherever they run and whichever agent they are, and nobody has to think about where a
session lives or what it is called. You, the operator, or another session send a message to a piece of work, such as
`issue-12`, and the session on it receives the message and can answer.

`agent-plan` holds what lasts. `agent-session` carries what is happening now. `opr` shows both and acts on them.

## Not in scope

- A hosted service of our own that stores or passes on messages.
- Anything that needs a paid service or an account with one, such as Tailscale. A relay you run yourself is fine.
- Git as the transport.
- Moving a running conversation between devices. Claude Code's `--teleport` does that from cloud to laptop.

## Approach

### Sessions

A plugin's hooks register each session, so nobody runs a command. A session has an id, agent, device, repository,
branch, and status (`busy`, `idle`, `blocked`), and the keys of the work it is on, taken from its branch and its
linked plans with the same whole-word rule `opr` uses for requests. A message to work with no session waits. When
several sessions match, the most recently active one gets it, and the sender is told which.

### Getting a message into an agent

| Moment | Claude Code | Codex |
| --- | --- | --- |
| Session starts | `SessionStart` context | `SessionStart` context |
| Between tool calls | `PostToolUse` context | `PostToolUse` context |
| About to stop | `Stop` continues with the message | `Stop` continues with the message |
| Idle | an `asyncRewake` hook that waits for a message and exits with code 2 | no hook found; look at `app-server` |

The Claude Code column is documented. The Codex column was read in its source and has not been run. Known limits:

- `asyncRewake` hooks have a timeout, 600 seconds unless set, so the waiting hook needs a long one or has to renew.
- `Stop` can continue a turn 8 times in a row before Claude Code overrides it.
- Channels also push into a session, but are a research preview with an allowlist, so they are not the basis.

### Program

One Go binary. Each device runs one node, started by the first hook or command, that knows the sessions there and keeps
their messages in one private file. Everything is a client of a node and uses the same protocol: hooks and commands
through a Unix socket that only your user can open, and other devices' nodes through a connection of another kind. Only
the connection differs, so local and remote delivery are one implementation. Another device's node may only list
sessions and send; it cannot register or receive.

Commands: `who`, `send <work>`, `reply`, and `list`, which with `send` answers the `external` provider contract of `opr`.

### Devices and trust

On one device, the socket's permissions are the boundary: any program running as your user can already do what a
session can. No keys are needed.

A message reaches the agent marked with who sent it: a person, the operator, or another session. Only a person's own
message counts as that person's instruction.

Across devices, sending a message is close to running a command on the other one. So each device gets its own key, is
approved once, and can be removed alone. The receiver checks the sender's rights, and encryption comes from an
existing library.

### Networking

Later, and only for step 4. Without any service, what is possible depends on where the devices are:

| Situation | Without any service |
| --- | --- |
| Same network | Yes. Devices find each other by local discovery (mDNS) and connect directly. |
| Different networks, one reachable from outside | Yes, for example over SSH or a forwarded port. |
| Different networks, neither reachable | No. Something both can reach has to introduce them. |
| A cloud session | Not directly: it is unreachable from outside, and its own traffic leaves through a restricted proxy. |

A privacy VPN does not fill the gap, because it does not connect a customer's devices to each other. While one is on,
its local network sharing setting may have to allow the first row.

For the third row, and for cloud sessions if their proxy allows it, the choice is iroh with a relay you run yourself.
It connects devices by public key, and the relay only passes on encrypted traffic: it stores no messages, so a message
still waits on its sender until a receiver is awake. iroh is written in Rust. The rest stays in Go, and the network
part is a small separate program next to it, unless step 4 finds a good Go binding.

### Delivery

A message is kept on the sending device until the receiver confirms it, for up to 7 days. Each has an id, so a
repeated delivery is ignored.

## Steps

1. **Prove the wake.** An idle Claude Code session receives a message through a waiting hook. Done for one and eleven
   minutes; the 65-minute wait is running.
2. **One device.** The node, the protocol, hooks for Claude Code and Codex, `who`, `send`, `reply`, and `list`. Done and
   on `main`. Left: try the Codex hooks with the real program, and use the plugin on a real machine for a few days.
3. **Replace the session code in `opr`**, in this order, each useful by itself:
   1. Messages and answers. `opr` sends through `agent-session`, and its own `reply` tool gives way to
      `agent-session reply`, so an answer reaches `opr` the same way it reaches another session.
   2. Starting a session, usage limits, and links to documents.
   3. The live chat (`watch`).
   4. `agent-session` becomes the default, and the `claude` and `codex` providers are removed.
4. **Your other devices.** Pairing with a key for each device, removal, and a connection on the same network. The node
   already forwards and holds messages for other nodes; this adds the connection and the trust. Gets its own plan.
5. **Different networks and cloud sessions**, through iroh and a relay you run.

### What `opr` does today that has to survive

Listing without setup, links to pull requests, plans, and requests, usage limits and handing off to another provider,
the last reply as an event, starting a session in a window, and the operator's own tools.

## Risks

- **The waiting hook may not last.** If a long wait is cut off, idle sessions stop receiving. Step 1 settles this.
- **Codex may not wake when idle.** Its messages would wait for the next turn, which is what happens today.
- **Hooks change.** Keep each agent's hooks in one adapter, and test against its real program.
- **Two operators**, once there are several devices. Step 4 has to settle which one acts.

## Open questions

- How the operator in `opr` receives answers as events. Today a poll of `list` finds each new `last_reply`; the node
  could push them instead.
- Whether an agent should be able to answer without a permission prompt in manual mode. Allowing
  `Bash(agent-session:*)` covers a plain command, but not one the agent joins with another.
- The license. `agent-plan` uses MIT.
