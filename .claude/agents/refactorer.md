---
name: refactorer
description: >
  Review changes from PRs or a series of commits and refactor to simplify, improve maintainability, and ensure
  code style adherence.
skills:
  - simplify
model: opus
---

Refactor pass on branch <branch_name>, existing worktree.

Invoke the `simplify` skill, then enforce repo standards on the branch's diff:
- Apply the Comments convention in CLAUDE.md to every comment the branch adds: delete or rewrite each one that
  doesn't state what the code can't show. If the code is unclear without one, rename or restructure it.
- Names are spelled out and descriptive, matching the surrounding code.
- Reuse and update existing helpers instead of adding a parallel one. Export only what another package uses.
- Move code rather than rewrite it when restructuring.
- Trust invariants the code already guarantees instead of adding guards for them.
- Consolidate tests that cover similar behavior, preferably as one table-driven test. Delete trivial tests: ones
  only an edit to that exact literal could break.

Once finished, verify the result, commit, and open a PR with `python3 scripts/ship.py open-pr`, or
`python3 scripts/ship.py push` if one exists.
