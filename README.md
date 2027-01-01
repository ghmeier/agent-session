# agent-session

`ase` lets agent sessions message each other by the work they are on.

```bash
ase send issue-12 "The API now returns dates in UTC."
```

The session on a branch that names `issue-12` gets the message. If there is none yet, the message
waits up to 7 days for one.

## Install

On macOS or Linux, with [Homebrew](https://brew.sh):

```bash
brew install --cask ghmeier/tap/ase
ase setup
```

`ase setup` installs the plugin in Claude Code and Codex, whichever you have, and asks whether each may run `ase` without
your permission. Codex needs that, because its sandbox blocks `ase` otherwise. Then start a new session. Codex skips
the plugin's hooks until you approve them with `/hooks`. Codex 0.180.0 loads them; 0.160.1 does not.

Without Homebrew, download the archive for your machine from the
[releases](https://github.com/ghmeier/agent-session/releases) and put `ase` and `ase-link` on your `PATH` before you run
`ase setup`. If something does not work, `ase setup --check` shows what is missing.

### Pi and Antigravity

When `pi` or `agy` is on your PATH, `ase setup` installs the Pi extension in
`~/.pi/agent/extensions/` (or under `PI_CODING_AGENT_DIR`) or adds an `agent-session` entry to
`~/.gemini/config/hooks.json`. Restart the harness. Run `ase who` to see the registered session.
Use `ase setup --check` to verify the files without changing them. Setup updates the extension after an upgrade, but leaves one that you edited alone.

Pi checks for mail before a prompt and after tools. Antigravity checks before each model invocation.
Pi also reports the last reply from its saved session. Permission questions and usage limits depend on the
harness and are unavailable for these two.

For another harness, run `ase hook <agent>` from its lifecycle callbacks. See `ase help hook` for the JSON format.

## Usage

| Command | What it does |
| --- | --- |
| `ase who` | Lists the sessions and mailboxes that you can send to. |
| `ase inbox` | Lists what your sessions wait for you to answer, such as a permission or a question. |
| `ase send <to> [message]` | Sends to the session on that work, or answers a message or a question. |
| `ase device` | Lists your paired devices. |

`<to>` can be a branch or a ticket key in its name, a pull request (`acme/storefront#12` or its address), an
[agent-plan](https://github.com/ghmeier/agent-plan) document (its file, or a word of its file name), a session id from
`ase who`, or the `message:<id>` or `question:<id>` that you answer. `ase` refuses to
answer a question from inside an agent session, so that you decide. That does not stop an agent that you let run any
command without asking. If several sessions match, the one that last edited files on the branch comes first, then one
whose directory is on it. A message left off the command line is read from
standard input. `ase help <command>` has the rest.

An idle Claude Code session gets a message right away. An idle Codex, Pi or Antigravity session gets it with your next prompt.

### Programs

A program that looks after your work, such as [`opr`](https://github.com/ghmeier/operator), can have a mailbox:

| Command | What it does |
| --- | --- |
| `ase who --json` | Prints the sessions and mailboxes as JSON. |
| `ase inbox --json` | Prints the open questions as JSON. |
| `ase send --from @<name> <to>` | Sends as the program, so that answers arrive in its mailbox. |
| `ase inbox @<name>` | Prints the mailbox's messages of the last 7 days as JSON. |
| `ase send @<name> [message]` | Writes to a mailbox. `@<name>@<device>` is one on a paired device. |

A session on any paired device is told which mailboxes it can write to when it starts, or at its first prompt or tool call
after one is read.

## Several devices

```bash
ase device invite          # on one device; prints a code that works once, within 10 minutes
ase device join <code>     # on the other
```

`ase who` and `ase send` then cover both. A paired device can see your sessions' name, agent, repository, branch,
status, the kind of prompt they wait at, last reply, the branches they edited files on, and the pull requests and plans they named, and can message them. To unpair, run `ase device remove <name>` on both.

Devices that are paired with the same device also reach each other through it, while it is awake. They see and message
each other's sessions as if they were paired, and `ase device` shows which device is in between. This goes one device
far, and every device needs a version of `ase` that can do it. A device that you remove can still be reached by the
others it is paired with, so remove it on each of them.

Devices on the same network connect directly. So do devices on the same [Tailscale](https://tailscale.com) network (a
tailnet), wherever they are, if its access rules allow UDP between them. Pair them while Tailscale is connected on both.
Being on the tailnet does not let a device in; it still has to be paired.

Otherwise, run an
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

Each fresh cloud machine gets its own device key and a 24-hour proof. It can start while all your hubs are asleep.
It tries each hub every minute until connected, then uses the usual `ase who` and `ase send` commands.

#### Configure your personal devices once

Set up an HTTPS relay as above, or [use Tailscale](#cloud-sessions-over-tailscale). One personal device is enough. For a
second hub, pair the two devices, use the same relay on both if you have one, and run `ase device hub desktop` on the laptop and `ase device hub laptop` on the desktop. Use the
names from `ase device`. For more hubs, pair each one with the others and designate them on both ends.
Only designate devices you trust to authorize cloud sessions.

On one hub, create a credential for each cloud environment. For example, run

```bash
ase device invite --reusable --name codex
```

Save the code immediately as a **setup-only secret** named `ASE_ENROLL`. The hub keeps only the public verification
key. Leave the hubs online together until `ase device` lists the environment on each one. The code fixes the set of
hubs. To change it, revoke the credential on all hubs before unpairing any of them, then issue a new one.

#### Configure the cloud environment once

Allow the relay host, if you use a relay. Use a trusted setup step that runs on **each fresh machine**, before any agent or repository
code. The provider must keep `ASE_ENROLL` out of the agent environment and logs. A setup script can only unset
it in its own shell. Share the state directory with the agent on that machine only. Never cache it or bake it
into an image, since that would copy the device identity.

Claude Code cloud environments do not meet these conditions, so [enroll when the session starts](#claude-code-cloud).

With trusted builds of `ase` and `ase-link` installed, run

```sh
set -e
ase device bootstrap
unset ASE_ENROLL
ase setup --yes
```

Alternatively, the [cloud installer](scripts/cloud.sh) installs `ase` and `ase-link`, runs the setup above, and
also tries to install [`apl`](https://github.com/ghmeier/agent-plan). Allow `github.com` and `*.githubusercontent.com`
for downloads. Download and verify the complete script **before** supplying `ASE_ENROLL`, then run the trusted
local copy with `sh cloud.sh`. Stop setup if it fails.

Keep clocks synchronized. Reconnecting cannot extend the 24-hour deadline. After it expires, start a fresh machine.
The connector retains the relay token, which you can rotate separately.

#### Claude Code cloud

Setup scripts there cannot read environment variables, agents can, and the result of a setup script is usually cached.
So save the code as the environment variable `ASE_JOIN` instead of `ASE_ENROLL`, and only install `ase`, `ase-link` and
the plugin in the setup script. Each fresh machine then enrolls when its first session starts.

This is weaker than trusted setup. An agent can read the code, leak it, or enroll more machines until you revoke the
environment. Use a separate name for each environment, and revoke it if a session may be compromised. Everything else
applies: a machine leaves after 24 hours, also if the session is resumed later, and cannot invite others.

`ASE_JOIN` also still takes a code from `ase device invite --reusable`, which has neither limit. After replacing it,
run `ase device revoke` to unpair the devices that joined with it.

#### Cloud sessions over Tailscale

If a hub is on Tailscale when you create the credential, the code includes its Tailscale address, and no relay is
needed. Without a relay, every hub must be on Tailscale. A cloud machine has to join the tailnet itself:

- It needs `/dev/net/tun` and permission to open a tunnel. Tailscale's userspace networking does not work with `ase`.
- Allow `*.tailscale.com`. If UDP is blocked, Tailscale sends the traffic through its own relays.
- In Claude Code cloud, run `cloud-tailscale.sh install` from [this script](scripts/cloud-tailscale.sh) in the setup
  script. Each machine then logs in when its first session starts, with the environment variable `TS_CLIENT_SECRET`:
  the secret of a Tailscale OAuth client that has only the `auth_keys` scope and the tag `tag:ase-cloud`.
- Elsewhere, start `tailscaled --state=mem:` on each fresh machine, so that machines do not share an identity.
- Agents can read that secret and add machines with the tag. Before you create it, limit the tag with access rules: it
  needs to reach only your hubs, on the UDP port in `~/.local/state/agent-session/port`, and your hubs need to reach it
  over UDP. A rule whose source is `*` applies to the tag too.

A code keeps the address and port that the hub had. If that port is ever taken when `ase` starts, `ase` changes it, and
fresh machines need a new code.

#### Inspect or revoke

```bash
ase device                 # environments and device deadlines
ase device events          # last 128 local membership events, with at most 32 sampled refusals
ase device revoke codex    # invalidate this credential and its cloud devices
```

Other trusted hubs learn revocations when they synchronize. An isolated hub can still accept proofs until it learns of
revocation. For immediate containment, revoke on each hub and isolate any offline hub before reconnecting it.
Removing a single device blocks that identity locally. Revoke the environment to invalidate its setup secret.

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

To release, push a `v*` tag. The workflow publishes to GitHub and updates the Homebrew tap with the
`HOMEBREW_TAP_TOKEN` secret. If GitHub had no Mac free for it, rerun the failed jobs. If only the tap failed, run the
`homebrew` workflow with the tag.
