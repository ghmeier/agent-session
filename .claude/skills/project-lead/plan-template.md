---
title: [Feature name]
status: active
last_pr:
next_step: [One line]
---
# Implementation Plan: [Feature name]

## Goal

[What changes for users and why. Link the research.]

## PR Dependency Graph

main ─── PR 1: (description)
  │        └── PR 2: (description)
  └── PR 3: (description)

| Wave | PRs | Needs |
|------|-----|-------|
| 1 (parallel) | PR 1, PR 3 | Nothing |
| 2 | PR 2 | PR 1 |

## PRs

### PR 1: [Name]
- **Branch:** `descriptive-name` (from `main`)
- **Scope:** [What changes]
- **Key files:** `internal/node/node.go`
- **Follow:** [The existing code to copy]
- **Tests:** [Behavior to cover]
- **Done when:** [Acceptance criteria]

## Risks and open decisions

## Review Patterns

[What earlier PRs taught that later ones need]
