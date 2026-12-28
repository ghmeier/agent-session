# CLAUDE.md

## What this is

`ase` lets agent sessions (Claude Code, Codex) message each other by the work they are on. It is a Go
command-line program and a background node per machine. `link/` is `ase-link`, a Rust connector built on iroh
that the node starts to reach paired devices. Releases ship `ase` and `ase-link` together.

## Commands

```bash
make test                                 # go test -race ./...
go vet ./... && gofmt -l .                # both must be clean
go test ./internal/hook/ -run TestName    # one package or test while iterating
cargo test --locked --manifest-path link/Cargo.toml
python3 scripts/ship.py verify            # checks what the branch changed; see the implementer skill
```

Never run a bare `go build`: it writes an `ase` binary into the working tree. Never run `make install`,
`ase setup`, `ase device` or `ase send` while working here. They change the installed program, the running
node, or the mailboxes and paired devices under the home directory. To try the program, build it with
`go build -o <path outside the repository> ./cmd/ase` and set `AGENT_SESSION_HOME` to a temporary directory.

Releases are made by pushing a `v*` tag. Never tag.

## Layout

- `cmd/ase`: the command-line parser and help text.
- `internal/node`: the node that holds sessions, messages and devices, and the `ase-link` bridge (`link.go`).
- `internal/client`: how commands reach the node over its socket, and where its state lives.
- `internal/hook`: what the agent hooks read and print. `internal/setup` installs the plugin into each agent.
- `internal/protocol`: messages and how a message finds its session. `internal/enrollment`: cloud credentials.
  `internal/checkout` and `internal/process` read a session's repository and agent process.
- `scripts/cloud*.sh`, `plugin/` and `.claude-plugin/` are the product users install. `.goreleaser.yaml` archives
  only `LICENSE`, `README.md`, `ase` and `ase-link`, so nothing under `.claude/` or `scripts/ship.py` may be added
  to a release.
- `plans/` holds an older plan. New plans, research and handoffs are written with `apl` into `.apl/`, named
  `<type>/<YYYY-MM-DD>-<slug>`.

## Boundaries to keep

- Only `internal/node` starts `ase-link`; everything else talks to the node through `internal/client`.
- Tests never touch the real state directory, mailboxes or agent configuration: they use temporary directories
  and `AGENT_SESSION_HOME`. The `internal/node` tests that start the real connector skip silently when `ase-link`
  is not on `PATH`, and CI puts `link/target/debug` there.
- The setup credential in the environment is removed before `ase` starts any subprocess. Keep it that way.
- The README covers setup and everyday use only.

## Conventions

**Names.** Spelled out and descriptive, matching the surrounding code. No abbreviations or invented shorthand.

**Comments.** Code has no comments by default. Keep one only when it states what a reader could not learn from
the code: a surprising behavior of an external tool that the code works around, or a rule decided elsewhere. If
code needs explaining, rename or restructure it. The comment judge from the `judges` plugin enforces this.

**Tests.** Name each test by subject and expected behavior, as in
`TestRecipientPrefersTheIDThenTheSendersRepositoryThenTheLatest`. A test earns its place by catching a realistic
regression that no other test catches. Assert against the fixture's own values, not retyped literals.

## Working here

- Worktrees are managed with [worktrunk](https://worktrunk.dev): `wt switch --create <branch> --base origin/main`.
- Larger work follows the `project-lead` skill, which delegates to the `implementer`, `refactorer` and
  `code-reviewer` agents. Pull requests are opened with `scripts/ship.py`, never `gh pr create`.
- Pull request titles are plain sentences with no prefix, such as "Stop holding up session start to wait for a
  mailbox". The body is the notes, then the verify line. Commit messages and descriptions are prose a reviewer
  skims: what changed and why, in plain language.
