---
name: implementer
description: >
  Implement a single, focused task within a git worktree. Use when asked to "work on this task", "fix this bug",
  "create this feature", or when delegated a specific task by a project lead. The implementer sets up a worktree,
  explores patterns, writes code and tests, verifies, and pushes or opens a PR. Works on one PR at a time with
  minimal, focused changes.
---

CLAUDE.md has the commands, layout, boundaries and conventions. This skill covers the order of work and what
CLAUDE.md, `scripts/ship.py` and the hooks don't.

## 1. Set up

```bash
git fetch origin
wt switch --create descriptive-name --base origin/main   # or the parent branch, for a stacked PR
```

Never use `git checkout -b` or `git worktree add`. If the task is unclear after reading the files it names, ask
before starting.

## 2. Explore and implement

Find the closest existing implementation and follow it: `internal/hook` and `internal/setup` for what agents run,
`internal/node` for the node's behavior. Write the test first when you can. Comments are judged on every edit and
refused when they fail: do what the verdict says instead of rewording to get past it. Reasoning for the reviewer
goes in the PR notes.

- Messages and the node's requests also reach paired devices running other versions, and nodes restart when an
  older one is found (`client.BuiltHeader`). Keep older versions working, or say in the notes what must update.
- `plugin/` runs in every user's session. A hook must be fast, quiet, and harmless when `ase` is not installed.
- A mistake in `scripts/cloud*.sh` or `plugin/` reaches users on the next release. Say so in the notes.

## 3. Test

Copy the style of the nearest test file.

- Give each test its own temporary state directory and fake agent programs, as `internal/setup/setup_test.go`
  does. A test that reads or writes the real home directory, the node socket, a mailbox or a paired device
  could change the developer's own sessions.
- Give related sessions and messages different IDs, so a test fails when the code picks the wrong one.
- A test that needs the connector goes in `internal/node`, where it skips without `ase-link` on `PATH`.
- Run only what you changed, for example `go test -race ./internal/hook/ -run TestName`.

## 4. Verify and finish

1. If a project lead didn't dispatch you, run the `simplify` skill on your diff.
2. Run `python3 scripts/ship.py verify`, fix what it reports, and commit. A change to `internal/node` or `link/`
   builds the connector, which takes minutes when cold: run it with `run_in_background: true`.
3. If a project lead dispatched you, run `python3 scripts/ship.py push`: the refactorer opens the PR. Otherwise run
   `python3 scripts/ship.py open-pr --title "<plain sentence>" --notes <file>`.
4. Report the branch, the PR URL if you opened one, and a one-paragraph summary. Then end your run.

## Review comments

Read the whole thread first, and check with the PR owner before acting on anyone else's comment. Reply only to a
question that hasn't been answered, and answer it even if your code change does too:

```bash
gh api repos/{owner}/{repo}/pulls/{pr_number}/comments --method POST -F in_reply_to={comment_id} -f body="<your reply>"
```
