---
title: One-command setup and clearer output
status: active
tags: [cli]
created: 2026-12-23
updated: 2026-12-23
---

# One-command setup and clearer output

## Goal

Installing `ase` takes two commands, and everything it prints says what happened and what to do next. The everyday
commands (`who`, `send`, `reply`) stand apart from pairing devices and from what programs and hooks call.

## Problems found

- Setup is up to six steps across two agents, including editing a rules file by hand. Nothing checks the result.
- `ase send --help` queues a message to work called `--help` for 7 days. No command has its own help.
- Help lists 15 entries at one level, internal ones included.
- `who` prints full ids and a device column even with one device, does not mark your own session, and leaves out the
  pull requests and plans that `send` accepts.
- `send` to a mistyped name looks like success, and does not say when the recipient will read the message.
- `device` repeats one long line for every cloud machine that has gone away, and `device relay` prints nothing.
- Two versions of `ase` on `PATH` go unnoticed.

## Approach

- `ase setup` installs the plugin in Claude Code and Codex, whichever are there, through their own commands. It asks
  before letting an agent run `ase` without permission; `--yes` agrees, for scripts. Running it again changes nothing.
- `ase setup --check` changes nothing and exits with 1 when something is missing.
- Help has a short list for people, and `ase help <command>` for the rest. Unknown options are errors.
- `who` shows short ids, which `send` accepts.

## What stays the same

`opr` calls `ase list`, `ase inbox @opr`, and `ase send --from @opr <id>`. Their arguments and JSON do not change. The
Codex hook commands do not change either, because Codex asks the user to review a hook again after any edit.

## Steps

1. Help and argument checks. Done.
2. Output of `who`, `send`, and `device`. Done.
3. `ase setup`. Done, and tried against the real `claude` and `codex` with empty configuration directories.
4. A shorter README, and a Homebrew note that points to `ase setup`. Done.
5. Review, merge, and release. The README describes `ase setup`, so release soon after merging.

The code is on the branch `setup-and-clearer-output`, in an open pull request.
