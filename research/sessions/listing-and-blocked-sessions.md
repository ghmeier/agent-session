---
title: Session listing and blocked sessions
status: draft
tags: []
created: 2026-12-29
updated: 2026-12-29
---
# Session listing and blocked sessions

Asked for by the user through `opr`. The proposal is [[plan/sessions/listing-and-blocked-sessions.md]].

## Question

1. What does `ase list` lack before `opr` can use it instead of `claude agents --json`?
2. Which kinds of waiting can `ase` see, and which can be answered from outside the session?

Tests ran on 2026-12-29 in throwaway sessions with a separate `ase` node: Claude Code 2.1.358 (Haiku), Codex 0.160.1,
`ase` 0.3.2. **Tested**, **read** (code or docs), and **not tested** are marked.

## Findings: the listing

**Why `ase` says idle when Claude says busy (tested).** The guess was right. `ase` marks a session idle at every `Stop`
hook. Claude keeps its own status for each session:

| After the turn ends, while this still runs | Claude's session file | `claude agents --json` | `ase` |
| --- | --- | --- | --- |
| a background subagent | `busy` | `busy` | `idle` |
| a background shell command or a monitor | `shell` | `busy` | `idle` |
| nothing | `idle` | `idle` | `idle` |

The `busy` for a session with `shell` in its file was seen on a real session, not on the throwaway one.

For message delivery, `idle` is correct: such a session can be woken. The node hands messages to the waiting hook only
while its status is `idle` (`take` in `internal/node/node.go`), so storing `busy` there would stop the wake.

**Where Claude keeps it (tested).** `~/.claude/sessions/<process id>.json` has `sessionId`, `name`, `cwd`, `status`, and
`waitingFor`. `ase` already stores each session's process id. The file is not documented. Reading all of them took 0.5 ms;
`ase list` took 8 ms and `claude agents --json` 133 ms (medians of 7).

Documented alternatives cover only part: the `Stop` hook receives `background_tasks` (tested), and `session_title` leaves
out names that Claude generated (read).

**The other gaps**

- **Name and directory:** both are in the session file. `ase` also stores the directory, but does not print it.
- **Agent:** `ase` stores it but `list` prints it only inside the name. `opr` needs it to choose a provider.
- **Usage limits:** `claude agents --json` does not have them either. `opr` reads them from the transcript, which it finds by
  session id (read). It can keep doing that.
- **Background session 3a4e861c:** it has no running process and was last updated on August 4. `ase` lists sessions that
  registered and whose process runs. Whether a running background session registers was not tested.
- **Sessions without the plugin** are never in `ase list`.

## Findings: blocked sessions

**What sets and clears the status in Claude Code (tested)**

| Case | Claude | `ase` |
| --- | --- | --- |
| Permission prompt, question, or plan approval opens | `waiting` | `blocked` |
| Approved or answered in the terminal | clears | clears |
| Refused, or Escape | `idle` | **stays `blocked`** until the next prompt |
| A background subagent's prompt opens | `waiting` | `blocked` |
| That prompt is approved | clears at once | clears 1.5 s later, when the main session runs again |

Refusing or pressing Escape runs neither `PostToolUse` nor `Stop`. It runs `Interrupt` (Claude Code 2.1.335 or later),
which the plugin does not use.

**What it waits for.** `ase` does not keep it. Claude's `waitingFor` said `permission prompt` for a permission prompt. The
documented others are `input needed`, `sandbox request`, `worker request`, and `dialog open`. The `PermissionRequest` hook
receives the details (tested): the command, the question with its options, or the whole plan.

**`opr` misses ordinary blocked Claude sessions (read, plus the live status).** Claude reports `waiting`, but `statusOf` in
`plugins/agentsessions/claude/claude.go` knows only `idle`, `busy`, and `blocked`, so it becomes `unknown`. Claude's
listing wins over `ase`'s for the same session, so neither the ❗ nor the `session_blocked` event appears.

**A message does not reach a blocked session (tested).** It stays pending while the prompt is open and does not answer it.
After Escape it stays pending too, although the session is idle.

**Answering from outside: Claude Code (tested).** A `PermissionRequest` hook that has not returned leaves the dialog usable
in the terminal, and can still answer it. This worked for a permission prompt, a question, and a plan approval.

- If the terminal answers first, a later answer from the hook does nothing.
- The hook is not stopped then: one still ran 27 s later. It has to be released.
- An `Interrupt` hook cannot wake the session. With the plugin's waiting hook there, the message was taken and never shown.
- **A held hook hides a background subagent's prompt in the terminal.** It stayed hidden for the 31 s it was watched, and
  the session's status said `busy`. When the hook ended without an answer, the prompt appeared and the status became
  `waiting`. An answer from the hook did work, also for the second of two subagents while the first was still held.
- Parallel calls of the main session ask one at a time: the second hook ran only after the first prompt was answered.
- The hook's input has no id for the request. `agent_id` tells subagents apart.
- Not tested: a foreground subagent, sandbox requests, and MCP forms.

**Answering from outside: Codex**

- A second client on the same app server received a pending command approval and answered it (tested, private server). Its
  status said `waitingOnApproval`.
- The protocol has `waitingOnUserInput` and a request for questions (read in the generated schema, not tested).
- An ordinary `codex` 0.160.1 session had not opened the shared control socket when checked before its first prompt, so
  there was nothing to connect to. The docs for newer versions suggest a shared server by default (read).
- Codex runs a `PermissionRequest` hook before it shows its dialog (read), so holding the hook would hide the prompt.
- The hooks of the plugin and of the test did not run in these sessions, so when Codex sets and clears `blocked` is
  **not tested**.

**Security (read)**

- Any program that runs as the user can use the node's socket, agent sessions included. An answer command would let one
  session approve another's actions unless it is refused.
- Since #18, agents treat a message from any session as the user's word, approvals included. That does not open a prompt,
  because a blocked session reads no messages. An answer command would extend that trust to permission prompts.
- A paired device sees a session's status. Commands, questions, and plans can hold private content.

## Sources

- Code: `internal/hook/hook.go`, `internal/node/node.go`, `internal/node/sharing.go`; `plugins/agentsessions` in
  `ghmeier/operator`.
- Claude Code: https://code.claude.com/docs/en/hooks, https://code.claude.com/docs/en/agent-view,
  https://code.claude.com/docs/en/cross-session-messaging
- Codex: https://learn.chatgpt.com/docs/hooks, https://learn.chatgpt.com/docs/app-server, and
  `codex app-server generate-json-schema`
