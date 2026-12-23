# agent-session

Agent sessions on your machine find each other and exchange messages, by the work they are on instead of by name.

```bash
agent-session send issue-12 "The API now returns dates in UTC."
```

Whichever Claude Code or Codex session is on a branch that names `issue-12` receives it: between two steps when it is
working, or right away when it is idle. When no session is on that work yet, the message waits for the next one, for
up to 7 days.

## Install

Install the program in one of these ways:

```bash
brew install ghmeier/tap/agent-session                    # macOS and Linux
go install github.com/ghmeier/agent-session@latest        # with Go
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

A message that is not on the command line is read from standard input. When several sessions are on the same work, one in
the sender's repository comes first, then the most recently active one.

## Mailboxes

A program that is not an agent session, such as a board, has a mailbox: a name that starts with `@`. It sends with
`agent-session send --from @opr <work>`, and the answers wait in `agent-session inbox @opr`. Reading a mailbox does not
empty it, so a program remembers the message ids it has handled.

## With operator

[`opr`](https://github.com/ghmeier/operator) can use this as its source of sessions:

```toml
[agent_sessions]
providers = ["external"]
command = ["agent-session"]
```

It lists sessions, marks their pull requests, sends messages, and shows answers. Starting sessions in a window of your
choosing, opening a chat, links to documents, and usage limits are not supported yet.

## What each agent supports

| | Claude Code | Codex |
| --- | --- | --- |
| Between steps, and before it stops | yes | built, not yet tried with the real program |
| While idle | yes | no; the message arrives with your next prompt |

## How it works

Each device runs one small program, a node, that knows the sessions there and holds their messages. The first hook or
command starts it, it stops when it has had no sessions for ten minutes, and it restarts by itself after an update.

Hooks and commands talk to the node over a socket that only your user can open. Nodes are built to talk to each other
with the same protocol, so a message takes the same path on one device as it does between two. Connecting devices is
not available yet.

## Trust

Everything is kept in `~/.local/state/agent-session`, which only your user can read; set `AGENT_SESSION_HOME` to move it.
Any program running as you can send a message. A message says whether it came from another session or from outside one,
and tells the agent to answer freely, but that another session cannot give your approval.

## Development

`make install` builds `~/.local/bin/agent-session`, and `make test` runs the tests. Pushing a tag such as `v0.1.0` builds
the release and updates the Homebrew tap, which needs a `HOMEBREW_TAP_TOKEN` secret that can write to `ghmeier/homebrew-tap`.
