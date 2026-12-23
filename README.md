# agent-session

Agent sessions on your devices find each other and exchange messages, by the work they are on instead of by name.

```bash
agent-session send issue-12 "The API now returns dates in UTC."
```

Whichever Claude Code or Codex session is on a branch that names `issue-12` receives it: between two steps when it is
working, or right away when it is idle. When no session is on that work yet, the message waits for the next one, for
up to 7 days.

## Install

Install the program in one of these ways:

```bash
brew install --cask ghmeier/tap/agent-session                    # macOS and Linux
go install github.com/ghmeier/agent-session@latest               # with Go; one device only
```

or download it from the [releases](https://github.com/ghmeier/agent-session/releases). Then add the plugin:

```bash
claude plugin marketplace add ghmeier/agent-session
claude plugin install agent-session@agent-session
```

Sessions that you start afterwards join by themselves. In Claude Code's manual mode an agent asks you before it sends
or answers; allow `Bash(agent-session:*)` in your settings to let it do so without asking.

## Commands

| Command | What it does |
| --- | --- |
| `agent-session who` | Lists the sessions, with their status and branch. |
| `agent-session send <work> [message]` | Sends to the session on a branch, a ticket key in the branch's name, or a session id. |
| `agent-session reply <message> [text]` | Answers a message. |
| `agent-session send @<name> [message]` | Leaves a message in a program's mailbox. |
| `agent-session inbox @<name>` | Prints a mailbox's messages of the last 7 days as JSON. |
| `agent-session list` | Prints the sessions as JSON. |
| `agent-session device` | Lists the paired devices. `device invite`, `join`, `remove`, and `relay` manage them. |

A message that is not on the command line is read from standard input. When several sessions are on the same work, one in
the sender's repository comes first, then the most recently active one.

## Several devices

Pair two devices once:

```bash
agent-session device invite          # on one; prints a code that works once, within 10 minutes
agent-session device join <code>     # on the other
```

From then on `who` lists the sessions of both, and `send`, `reply`, and mailboxes work between them without naming a
device. Pair each two devices that should talk. When the other device is asleep or has no sessions, a message waits on
the sender's for up to 7 days.

On the same network the devices find each other, with no service in between. A VPN can block that; most have a setting
that allows local network sharing.

On different networks they need a relay that both can reach, which you run yourself. It is
[iroh's](https://github.com/n0-computer/iroh/tree/main/iroh-relay), it passes on encrypted traffic, and it cannot read or
keep messages. Devices connect directly when their networks allow it. Give the relay a token so that only your devices
can use it, in its configuration file:

```toml
access.shared_token = ["<a long random token>"]
```

Then set it on one device before you invite another. The other one gets it from the invitation.

```bash
agent-session device relay https://<token>@relay.example.com
```

A paired device can see each session's agent, repository, branch, status, and last reply, and can send messages. It cannot
read messages meant for others, register sessions, or pair further devices. `agent-session device remove <name>` ends
that at once; run it on both.

## Mailboxes

A program that is not an agent session, such as a board, has a mailbox: a name that starts with `@`. It sends with
`agent-session send --from @opr <work>`, and the answers wait in `agent-session inbox @opr`. Reading a mailbox does not
empty it, so a program remembers the message ids it has handled.

## With operator

[`opr`](https://github.com/ghmeier/operator) uses `agent-session` for its messages when it is on your `PATH`, with
nothing to configure. It messages sessions from its boards and shows their answers.

## What each agent supports

| | Claude Code | Codex |
| --- | --- | --- |
| Between steps, and before it stops | yes | built, not yet tried with the real program |
| While idle | yes | no; the message arrives with your next prompt |

## How it works

Each device runs one small program, a node, that knows the sessions there and holds their messages. The first hook or
command starts it, it stops when it has had no sessions for ten minutes, and it restarts by itself after an update.

Hooks and commands talk to the node over a socket that only your user can open. Nodes talk to each other with the same
protocol, so a message takes the same path on one device as it does between two. Once a device is paired, the node runs
`agent-session-link`, a small Rust program that connects devices with [iroh](https://www.iroh.computer): each device has
its own key, and connections are encrypted. A device that is not paired can do nothing but
present an invitation.

## Trust

Everything is kept in `~/.local/state/agent-session`, which only your user can read; set `AGENT_SESSION_HOME` to move it.
Any program running as you can send a message. A message says whether it came from another session or from outside one,
and tells the agent to answer freely, but that another session cannot give your approval.

## Development

`make install` builds `~/.local/bin/agent-session`, `make install-link` the connector for other devices, which needs Rust, and `make test` runs the tests. Pushing a tag such as `v0.1.0` builds
the release and updates the Homebrew tap, which needs a `HOMEBREW_TAP_TOKEN` secret that can write to `ghmeier/homebrew-tap`.
