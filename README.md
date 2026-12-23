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

Then add the plugin, and start a new session.

Claude Code, where you can allow `Bash(ase:*)` in the settings to let agents send without asking you:

```bash
claude plugin marketplace add ghmeier/agent-session
claude plugin install agent-session@agent-session
```

Codex, which asks you to review the plugin's hooks before it runs them:

```bash
codex plugin marketplace add ghmeier/agent-session
codex plugin add agent-session@agent-session
```

Codex's sandbox blocks `ase` until you allow it in `~/.codex/rules/default.rules`:

```python
prefix_rule(pattern=["ase"], decision="allow")
```

An idle Claude Code session gets a message right away. An idle Codex session gets it with your next prompt.

## Usage

| Command | What it does |
| --- | --- |
| `ase who` | Lists the sessions, with their status and branch, and the mailboxes that programs are reading. |
| `ase send <work> [message]` | Sends to the session on a branch, ticket key, pull request, or plan, or to a session id. |
| `ase reply <message> [text]` | Answers a message. |
| `ase list` | Prints the sessions as JSON. |
| `ase send @<name> [message]` | Leaves a message in a program's mailbox. `@<name>@<device>` is one on a paired device. |
| `ase inbox @<name>` | Prints a mailbox's messages of the last 7 days as JSON. |
| `ase device` | Lists the paired devices. |

`<work>` can be a branch or a ticket key in its name, a pull request (`acme/storefront#12` or its address), or an
[agent-plan](https://github.com/ghmeier/agent-plan) document (its file, or a word of its file name). If several
sessions match, one on the branch comes first.

A message left off the command line is read from standard input. A program sends with
`ase send --from @<name> <work>` and reads the answers from its inbox. While a program reads a mailbox, new sessions on every paired device are told about
it, so they can write to it when they need something.

[`opr`](https://github.com/ghmeier/operator) uses `ase` automatically when it is on your `PATH`.

## Several devices

```bash
ase device invite          # on one device; prints a code that works once, within 10 minutes
ase device join <code>     # on the other
```

`ase who`, `send`, and `reply` then cover both. A paired device can see your sessions' agent, repository, branch,
status, last reply, and the pull requests and plans they named, and can message them. To unpair, run `ase device remove <name>` on both.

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

### Cloud sessions

A cloud session runs on a machine that is new each time. To pair every one of them with your computer by itself, set a
relay on your computer and print a code that can be used again:

```bash
ase device invite --reusable
```

In the cloud environment's settings, put the code in the variable `ASE_JOIN` and allow the relay's host. Its setup script
has to install `ase`, `ase-link`, and the plugin. Each new session then joins when it starts, and tries every minute
while your computer is asleep. Your computer forgets it after 7 days without contact.

Every program in those sessions can read the variable. Anyone with the code can pair, which lets them see and message
your sessions, so keep it like a password. `ase device revoke` ends the code and unpairs what joined with it.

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

To release, on a Mac with Rust from [rustup](https://rustup.rs) and `gh` logged in to an account that can write to
`ghmeier/homebrew-tap`:

```bash
brew install goreleaser zig cargo-zigbuild
git tag v0.2.0 && git push origin v0.2.0
make release   # publishes to GitHub and updates the Homebrew tap
```
