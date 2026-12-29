---
title: Accurate session status, and answering blocked sessions
status: completed
tags: []
created: 2026-12-29
updated: 2026-12-29
---
# Accurate session status, and answering blocked sessions

The user approved this on 2026-12-29, with as much session reading as possible in `ase`. The evidence is in [[research/sessions/listing-and-blocked-sessions.md]].

## Goal

- `ase list` is right about each session's status, name, and directory, so `opr` can use it for Claude sessions.
- `ase` reads sessions; `opr` shows them and acts on them.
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

**What moves to `ase`.** Both programs now read pull requests, plans, and last replies, each in its own way.
`ase list` becomes the one source:

| Read by `ase` | Stays in `opr` |
| --- | --- |
| name, agent, directory, repository, status, what it waits for | matching sessions to the rows of its boards |
| usage limit and when it resets | choosing a provider to hand off to |
| last reply | reply events and the chat |
| pull requests it opened or pushed to, apart from those it only mentioned | starting sessions, and not starting one twice |
| the same for Codex, from its session files | |

**Claimed branches.** A session has one branch today, that of its directory, so a session that works through
worktrees shows `main`. `ase` would also keep the branches where the session or its subagents edited files, found from the
edited file's checkout. The session that edited a branch last holds the claim. `ase send <branch>` and `opr` then find it.

**After Escape.** An `Interrupt` hook marks the session idle. It must not receive messages, because it cannot wake the
session.

**What it waits for.** The `PermissionRequest` hook passes the request to the node, which keeps it in memory, not on disk,
until the prompt closes. `ase list` prints the kind; the details have their own local command. Paired devices get the kind
only.

**Answering.** For the kinds the user allows, the Claude `PermissionRequest` hook waits for an answer from the node while
the dialog stays usable in the terminal. The first answer counts. The node releases the hook when the prompt closes, and
refuses an answer to a request that is no longer open.

A background subagent's prompt is not held, because holding it hides the prompt in the terminal. `opr` shows that the
session is blocked, and the user answers it in the terminal. The hook's input has no id for the request, so the node makes one.

**Who may answer.** Only the user, with a key in `opr` after seeing the full request:

- `opr`'s agent gets no tool for it, and an answer never includes "always allow".
- `ase answer` refuses a caller that runs inside an agent session, and is not available to paired devices.
- This stops an agent from answering by the normal route. It is not a hard boundary: a program running as the user can work
  around it, as it can already type into a terminal.

## Steps

1. **Status and names in `ase`.** The session file, the `Interrupt` hook, and `agent`, `directory`, and `waiting_for` in
   `ase list`. Try whether a waiting hook that stays open through a blocked prompt can wake the session after Escape;
   otherwise the message waits for the next prompt, and `ase send` says so.
2. **`opr` shows what a session waits for.** Needs step 1. `opr` already reads `waiting` as blocked since
   `ghmeier/operator` #128, so work there can start from `main`.
3. **`ase` reads the rest.** Claimed branches first, then usage limits, last replies, pull requests worked on, and Codex
   sessions. Check with the real program that Codex sessions register: in the research their hooks did not run.
4. **`opr` lists sessions only through `ase`.** It drops its own readers for Claude and Codex, and says to install `ase`
   when it is missing. This comes after a release of `ase` with step 3, so that `opr` loses nothing in between. Sessions
   without the plugin, and background sessions with no running process, leave the board.
5. **Answer from `opr`:** questions, plan approvals, and permission prompts. `ase answer` and the key in `opr`. First test
   subagent prompts and several at once.

Step 1 is useful alone. The later steps need it. Step 5 does not need steps 3 and 4.

## Risks

- **Claude changes its session file.** Status falls back to the hooks and names to today's description.
- **A held hook outlives its prompt.** The node releases it when the status leaves `waiting`. Its time limit needs a value above
  the default of 600 seconds, or later answers do nothing.
- **An answer reaches the wrong prompt.** Each request has its own id, and an answer names it.
