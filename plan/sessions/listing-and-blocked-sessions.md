---
title: Accurate session status, and answering blocked sessions
status: draft
tags: []
created: 2026-12-29
updated: 2026-12-29
---
# Accurate session status, and answering blocked sessions

Proposed; the user has not approved it. The evidence is in [[research/sessions/listing-and-blocked-sessions.md]].

## Goal

- `ase list` is right about each session's status, name, and directory, so `opr` can use it for Claude sessions.
- The user sees in `opr` that a session is blocked and on what, and can answer it there.

## Not in scope

- Answering from another device.
- Answering Codex. An ordinary session on the installed version could not be reached.
- Changing how agents treat messages from other sessions (#18).

## Approach

**Status.** When the node lists its own Claude sessions, it reads Claude's session file by process id and takes the name,
status, and kind of waiting from there: `busy` and `shell` become `busy`, and `waiting` becomes `blocked`. The status that
decides delivery stays as it is. If the file is missing or looks different, the hooks' status is used, as today. The file is
undocumented, so a test runs against the real program's format.

**After Escape.** An `Interrupt` hook marks the session idle. It must not receive messages, because it cannot wake the
session.

**What it waits for.** The `PermissionRequest` hook passes the request to the node, which keeps it in memory, not on disk,
until the prompt closes. `ase list` prints the kind; the details have their own local command. Paired devices get the kind
only.

**Answering.** For the kinds the user allows, the Claude `PermissionRequest` hook waits for an answer from the node while
the dialog stays usable in the terminal. The first answer counts. The node releases the hook when the prompt closes, and
refuses an answer to a request that is no longer open.

**Who may answer.** Only the user, with a key in `opr` after seeing the full request:

- `opr`'s agent gets no tool for it, and an answer never includes "always allow".
- `ase answer` refuses a caller that runs inside an agent session, and is not available to paired devices.
- This stops an agent from answering by the normal route. It is not a hard boundary: a program running as the user can work
  around it, as it can already type into a terminal.

## Steps

1. **Status and names in `ase`.** The session file, the `Interrupt` hook, and `agent`, `directory`, and `waiting_for` in
   `ase list`. Try whether a waiting hook that stays open through a blocked prompt can wake the session after Escape;
   otherwise the message waits for the next prompt, and `ase send` says so.
2. **`opr` shows blocked sessions.** Session 7bef2924 is making `opr` read `waiting` as blocked, with a test, in
   `ghmeier/operator` on its branch `share-duplicated-code`. Left for this plan: show what the session waits for, which
   needs step 1. That branch also changes `provider.go`, `tools.go`, and `chat.go` in `plugins/agentsessions`, so all `opr`
   work here (steps 2 to 5) starts from `main` after it merges.
3. **`opr` lists Claude sessions through `ase`.** It keeps reading usage limits from transcripts, and keeps
   `claude agents --json` for when `ase` is not installed. Sessions without the plugin, and background sessions with no
   running process, leave the board.
4. **Answer questions from `opr`.** `ase answer` and the key in `opr`. First test subagent prompts and several at once.
5. **Answer plan approvals and permission prompts**, if the user wants them, in the same way.

Step 1 is useful alone. The later steps need it.

## Risks

- **Claude changes its session file.** Status falls back to the hooks and names to today's description.
- **A held hook outlives its prompt.** The node releases it when the status leaves `waiting`. Its time limit needs a value above
  the default of 600 seconds, or later answers do nothing.
- **An answer reaches the wrong prompt.** Each request has its own id, and an answer names it.

## Open questions

For the user:

1. Which kinds may be answered from `opr`? Proposed: questions first, then plan approvals and permission prompts.
2. Does each answer have to come from the user? Proposed: yes, for every kind.
3. May sessions without the plugin and stopped background sessions leave the board in step 3? Proposed: yes.
