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
ase setup
```

`ase setup` installs the plugin in Claude Code and Codex, whichever you have, and asks whether each may run `ase` without
your permission. Codex needs that, because its sandbox blocks `ase` otherwise. Then start a new session. Codex asks you to
review the plugin's hooks first.

Without Homebrew, download the archive for your machine from the
[releases](https://github.com/ghmeier/agent-session/releases) and put `ase` and `ase-link` on your `PATH` before you run
`ase setup`. If something does not work, `ase setup --check` shows what is missing.

## Usage

| Command | What it does |
| --- | --- |
| `ase who` | Lists the sessions and mailboxes that you can send to. |
| `ase send <work> [message]` | Sends to the session on that work. |
| `ase reply <id> [message]` | Answers a message. |
| `ase device` | Lists your paired devices. |

`<work>` can be a branch or a ticket key in its name, a pull request (`acme/storefront#12` or its address), an
[agent-plan](https://github.com/ghmeier/agent-plan) document (its file, or a word of its file name), or a session id from
`ase who`. If several sessions match, one on the branch comes first. A message left off the command line is read from
standard input. `ase help <command>` has the rest.

An idle Claude Code session gets a message right away. An idle Codex session gets it with your next prompt.

### Programs

A program that looks after your work, such as [`opr`](https://github.com/ghmeier/operator), can have a mailbox:

| Command | What it does |
| --- | --- |
| `ase list` | Prints the sessions as JSON. |
| `ase send --from @<name> <work>` | Sends as the program, so that answers arrive in its mailbox. |
| `ase inbox @<name>` | Prints the mailbox's messages of the last 7 days as JSON. |
| `ase send @<name> [message]` | Writes to a mailbox. `@<name>@<device>` is one on a paired device. |

A session on any paired device is told which mailboxes it can write to when it starts, or at its first prompt or tool call
after one is read.

## Several devices

```bash
ase device invite          # on one device; prints a code that works once, within 10 minutes
ase device join <code>     # on the other
```

`ase who`, `send`, and `reply` then cover both. A paired device can see your sessions' agent, repository, branch,
status, last reply, and the pull requests and plans they named, and can message them. To unpair, run `ase device remove <name>` on both.

Devices that are paired with the same device also reach each other through it, while it is awake. They see and message
each other's sessions as if they were paired, and `ase device` shows which device is in between. This goes one device
far, and every device needs a version of `ase` that can do it. A device that you remove can still be reached by the
others it is paired with, so remove it on each of them.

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

In the cloud environment's settings, put the code in the variable `ASE_JOIN` and allow the relay's host. If you turned
off the default hosts, also allow `github.com` and `*.githubusercontent.com`. Make this the setup script:

```bash
curl -fsSL --retry 2 --max-time 20 https://github.com/ghmeier/agent-session/releases/latest/download/cloud.sh | sh || true
```

It installs `ase` and [`apl`](https://github.com/ghmeier/agent-plan), with their plugins and permissions. Each new
session then joins when it starts, and tries every minute while your computer is asleep. Your computer forgets it after
7 days without contact. Cloud sessions reach each other through your computer. Each is named after its id, such as
`cloud-3f2a`.

Keep the code private. `ase device revoke` ends it and unpairs what joined with it.

## Security

Any program running as you, and any paired device, can send a message, and agents are told to treat it as your word. So
an approval that you give in one session counts in all of them. State is kept in `~/.local/state/agent-session`,
readable only by you; set `AGENT_SESSION_HOME` to move it.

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
