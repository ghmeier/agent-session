#!/usr/bin/env bash
# PreToolUse hook on CronCreate and ScheduleWakeup: refuse schedules that poll a PR's CI.
#
# A recurring PR-watch prompt keeps firing in every open session until someone deletes it,
# long after CI is green, and each tick costs a full model turn plus any agents it wakes.
# scripts/wait-for-ci.sh blocks until CI is final instead, so nothing stays scheduled.
# Deploy watches are exempt because there is no blocking command for them yet.

set -euo pipefail

input=$(cat)

if [[ "$(jq -r '.tool_input.stop // false' <<<"$input")" == "true" ]]; then
  exit 0
fi

prompt=$(jq -r '.tool_input.prompt // empty' <<<"$input")

explicit_pr_ci='wait-for-ci|gh pr checks|statusCheckRollup|check[-_]runs|\bCI\b'
pr_reference='\bPRs?\b|#[0-9]{4,}'
watch_word='watch|check|status|poll'

if ! grep -qiE "$explicit_pr_ci" <<<"$prompt"; then
  if ! grep -qiE "$pr_reference" <<<"$prompt" || ! grep -qiE "$watch_word" <<<"$prompt"; then
    exit 0
  fi
fi
if grep -qi 'deploy' <<<"$prompt" && ! grep -qiE 'wait-for-ci|gh pr checks' <<<"$prompt"; then
  exit 0
fi

{
  echo "Blocked: don't schedule recurring PR CI checks."
  echo "Run \`./scripts/wait-for-ci.sh <pr_number>\` with the Bash tool and run_in_background: true,"
  echo "one call per PR. It exits with CI_VERDICT=<verdict> once CI is final, and the harness"
  echo "wakes you then. The output says what to do next."
} >&2
exit 2
