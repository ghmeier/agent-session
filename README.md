# agent-session

`ase` lets agent sessions message each other by the work they are on.

```bash
ase send issue-12 "The API now returns dates in UTC."
```

The Claude Code or Codex session on a branch that names `issue-12` gets the message. If there is none yet, the message
waits up to 7 days for one.

## Install

On macOS or Linux, with [Homebrew](https://brew.sh):

```bash
brew install --cask ghmeier/tap/ase
```

Or download the archive for your machine from the [releases](https://github.com/ghmeier/agent-session/releases) and put
`ase` and `ase-link` on your `PATH`.

Then add the plugin to Claude Code:

```bash
claude plugin marketplace add ghmeier/agent-session
claude plugin install agent-session@agent-session
```

Sessions you start afterwards join automatically. To let agents send without asking you, allow `Bash(ase:*)` in Claude
Code's settings.

The plugin also has Codex hooks, but they are untested. An idle Codex session gets a message with your next prompt.

## Usage

| Command | What it does |
| --- | --- |
| `ase who` | Lists the sessions, with their status and branch. |
| `ase send <work> [message]` | Sends to a branch, a ticket key in a branch's name, or a session id. |
| `ase reply <message> [text]` | Answers a message. |
| `ase list` | Prints the sessions as JSON. |
| `ase send @<name> [message]` | Leaves a message in a program's mailbox. |
| `ase inbox @<name>` | Prints a mailbox's messages of the last 7 days as JSON. |
| `ase device` | Lists the paired devices. |

A message left off the command line is read from standard input. A program sends with
`ase send --from @<name> <work>` and reads the answers from its inbox.

[`opr`](https://github.com/ghmeier/operator) uses `ase` automatically when it is on your `PATH`.

## Several devices

```bash
ase device invite          # on one device; prints a code that works once, within 10 minutes
ase device join <code>     # on the other
```

`ase who`, `send`, and `reply` then cover both. A paired device can see your sessions' agent, repository, branch,
status, and last reply, and can message them. To unpair, run `ase device remove <name>` on both.

Devices on the same network connect directly. On different networks, run an
[iroh relay](https://github.com/n0-computer/iroh/tree/main/iroh-relay) that both can reach, with a token in its
configuration:

```toml
access.shared_token = ["<a long random token>"]
```

Set it on one device before you invite the other:

```bash
ase device relay https://<token>@relay.example.com
```

Traffic between devices is encrypted, and the relay cannot read it.

## Security

Any program running as you can send a message. Agents are told that a message from another session cannot give your
approval. State is kept in `~/.local/state/agent-session`, readable only by you; set `AGENT_SESSION_HOME` to move it.

## Development

Requires Go, and Rust for `ase-link`.

```bash
make install        # builds ~/.local/bin/ase
make install-link   # builds ~/.local/bin/ase-link
make test
```

To release, push a `v*` tag. The workflow publishes to GitHub and updates the Homebrew tap with the
`HOMEBREW_TAP_TOKEN` secret.
