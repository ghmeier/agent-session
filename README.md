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

For a machine that starts fresh each time, use a **setup-only secret**. The agent can send, receive and reply as
usual. It gets a device key and a proof that expires 24 hours after setup. It does not need the credential that
authorizes other machines.

#### Configure your personal devices once

Set an HTTPS relay as above. One personal device is enough. To keep working when your laptop sleeps, pair a second
personal device with a one-time invitation and use the same relay on both. On the laptop run `ase device hub desktop`.
On the desktop run `ase device hub laptop`. Substitute the names from `ase device`. Only designate machines you trust
to authorize cloud sessions. For more hubs, pair and trust them with each other.

On one hub, create a credential for each cloud environment. For example, run

```bash
ase device invite --reusable --name codex
```

Save the printed code immediately. The hub keeps only a public verification key for it. Leave the hubs online together
until `ase device` lists the environment on each one. The credential includes the current set of hubs. To change that set,
revoke and reissue the credential. Removing a hub locally revokes the environments that include it on this device.
Revoke on all hubs before unpairing a hub, since it will no longer receive updates after removal.

#### Configure the cloud environment once

Use a trusted setup step that runs separately for **each new machine**, with the code as a setup-only secret named
`ASE_ENROLL`. Never put it in an agent's runtime variables. Allow the relay host. Do not cache the resulting state
or include it in a machine image. A snapshot taken after setup would copy the device identity. If your provider only
runs setup when building a shared image, use a separate trusted per-instance step or leave cloud enrollment disabled.

With trusted builds of `ase` and `ase-link` installed, run the following before starting any agents or repository code.
Use a new state directory, shared between setup and the agent on that machine only.

```sh
set -e
ase device bootstrap
unset ASE_ENROLL
ase setup --yes
```

If you use the bundled `scripts/cloud.sh` instead, download and verify the complete script **before** injecting
`ASE_ENROLL`, then execute that trusted local file and require a successful exit. The legacy download pipeline
below can report success after a failed download and exposes the secret to the downloader. Use it only for legacy
setup without `ASE_ENROLL`. A shell's `unset` cannot remove a variable from a parent process. The provider must
keep setup secrets out of the agent environment.

The machine can start offline. It tries the configured hubs every minute until connected, and uses the existing one-hop
message routing. Keep clocks synchronized. An active device cannot extend its deadline by reconnecting. After 24 hours
use a fresh machine with a new trusted setup. The relay token remains available to the connector and is separate from
the enrollment credential.

#### Inspect or revoke

```bash
ase device                 # environments and device deadlines
ase device events          # last 128 local membership events, with refusals sampled
ase device revoke codex    # invalidate this credential and its cloud devices
```

Other trusted hubs learn revocations when they synchronize. An isolated hub can still accept proofs until it learns of
revocation. For immediate containment, revoke on each hub and isolate any offline hub before reconnecting it.
Removing a single device blocks that identity locally. Revoke the environment to invalidate its setup secret.

#### Migrating from ASE_JOIN

Remove `ASE_JOIN` from runtime variables and revoke its old code with `ase device revoke` on the issuing machine.
Named credentials and the old code are independent. Upgrade every hub before enrolling new devices and revoke named
memberships before downgrading. Older versions do not enforce their deadlines.

#### Legacy cloud setup

The following mode leaves a reusable invitation available to the running agent. Prefer setup-only secrets where supported.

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
