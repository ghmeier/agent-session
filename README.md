# agent-session

Agent sessions on your machine find each other and exchange messages, by the work they are on instead of by name.

```bash
agent-session send issue-12 "The API now returns dates in UTC."
```

Whichever Claude Code or Codex session is on a branch that names `issue-12` receives it: between two steps when it is
working, or right away when it is idle. When no session is on that work yet, the message waits for the next one, for
up to 7 days.

## Install

```bash
git clone https://github.com/ghmeier/agent-session && cd agent-session
make install                       # builds ~/.local/bin/agent-session; needs Go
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
| `agent-session list` | Prints the sessions as JSON. |

A message that is not on the command line is read from standard input. When several sessions are on the same work, one in
the sender's repository comes first, then the most recently active one.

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
