#!/usr/bin/env bash
# Block until a PR's CI reaches a final state, then print one verdict and exit.
#
# Usage: scripts/wait-for-ci.sh <pr_number> [timeout_minutes]
#
# Run it with Bash `run_in_background: true`: the harness wakes the session when it
# exits, so nothing is scheduled and nothing keeps firing once CI is green.
#
# It prints the error from each failed check and what to do next. A run that was cancelled, or
# that only failed while setting up, is rerun once before it is reported.
#
# The last line of output is always `CI_VERDICT=<verdict>`. Exit codes:
#   0 green        every check passed or was skipped
#   1 failing      at least one check failed
#   2 cancelled    a check was cancelled again after a rerun and none failed
#   3 merged       PR merged
#   4 closed       PR closed without merging
#   5 conflicting  PR conflicts with its base, so GitHub never starts pull_request workflows
#   6 timeout      CI was still pending when the timeout elapsed
#   64 usage error
set -uo pipefail

pr_number="${1:-}"
timeout_minutes="${2:-60}"
poll_seconds=30

if [[ ! "$pr_number" =~ ^[0-9]+$ ]] || [[ ! "$timeout_minutes" =~ ^[0-9]+$ ]]; then
  echo "usage: $0 <pr_number> [timeout_minutes]" >&2
  exit 64
fi

finish() {
  [[ -n "${3:-}" ]] && echo "Next: $3"
  echo "CI_VERDICT=$1"
  exit "$2"
}

max_failures=3
setup_step='^(set up|setup|install|initialize|login|start|post|keep|.*checkout)'
log_dir=$(mktemp -d)
failures_file="$(git rev-parse --path-format=absolute --git-common-dir)/ci-failures-$pr_number"

run_of() { sed -nE 's#.*/actions/runs/([0-9]+).*#\1#p' <<<"$1"; }
job_of() { sed -nE 's#.*/job/([0-9]+).*#\1#p' <<<"$1"; }

failed_step() {
  gh api "repos/{owner}/{repo}/actions/jobs/$1" \
    --jq '[.steps[]? | select(.conclusion == "failure") | .name][0] // ""' 2>/dev/null
}

# gh prints the escape character in color codes as the two characters ^[.
# The error sits above the last ##[error] marker. The runner's shutdown output follows it, so the
# end of the log never shows what failed.
save_error_log() {
  gh run view --job "$1" --log-failed 2>/dev/null |
    sed -E $'s/(\x1b|\\^\\[)\\[[0-9;]*m//g; s/^[^\t]*\t[^\t]*\t(\xef\xbb\xbf)?[0-9TZ:.-]+ ?//' |
    awk '{ line[NR] = $0 } /^##\[error\]/ { last = NR } END { for (i = 1; i <= (last ? last : NR); i++) print line[i] }' >"$2"
}

print_error() {
  if grep -qE '^(--- FAIL|FAIL[[:space:]]|panic: |WARNING: DATA RACE)' "$1"; then
    awk '
      /^[[:space:]]*--- FAIL/ { shown = 0; print; inside = 1; next }
      inside && /^[[:space:]]+/ { if (++shown <= 12) print; next }
      { inside = 0 }
      /^(FAIL|panic: |WARNING: DATA RACE)/ || /^[^ ]+\.go:[0-9]+:[0-9]+: / { print }
    ' "$1" | cut -c1-300 | tail -60
  elif grep -qE '^(error(\[E[0-9]+\])?: |test result: FAILED)' "$1"; then
    awk '
      /^error(\[E[0-9]+\])?: / || /^[[:space:]]+--> / || /^test .* FAILED$/ || /panicked at / || /^test result: FAILED/ { print }
    ' "$1" | cut -c1-300 | tail -60
  else
    awk '/^##\[endgroup\]/ { n = 0; next } { line[++n] = $0 } END { for (i = (n > 40 ? n - 39 : 1); i <= n; i++) print line[i] }' "$1" | cut -c1-300
  fi
}

# Reruns each workflow run behind the given checks once. Succeeds only if something was rerun.
rerun_once() {
  local run reran=1
  while read -r run; do
    [[ -n "$run" ]] || continue
    [[ "$(gh api "repos/{owner}/{repo}/actions/runs/$run" --jq .run_attempt 2>/dev/null)" == 1 ]] || continue
    gh run rerun "$run" --failed >/dev/null 2>&1 && reran=0 && echo "Reran workflow run $run: $1"
  done < <(cut -f3 <<<"$2" | while read -r link; do run_of "$link"; done | sort -u)
  return $reran
}

only_setup_failed() {
  local link job
  while IFS=$'\t' read -r _ _ link; do
    job=$(job_of "$link")
    [[ -n "$job" ]] && failed_step "$job" | grep -qiE "$setup_step" || return 1
  done <<<"$1"
}

report_failures() {
  local name link job log count worst=0
  while IFS=$'\t' read -r _ name link; do
    printf '%s\t%s\n' "$name" "$head_sha" >>"$failures_file"
    count=$(sort -u "$failures_file" | awk -F'\t' -v name="$name" '$1 == name' | grep -c '')
    ((count > worst)) && worst=$count
    job=$(job_of "$link")
    if [[ -z "$job" ]]; then
      echo "--- $name failed: $link"
      continue
    fi
    log="$log_dir/$job.log"
    save_error_log "$job" "$log"
    echo "--- $name failed at \"$(failed_step "$job")\" (full log: $log)"
    print_error "$log"
  done <<<"$1"
  if ((worst >= max_failures)); then
    finish failing 1 "stop and ask the user. The same check has failed on $worst commits of this PR."
  fi
  finish failing 1 "fix the cause, run \`python3 scripts/ship.py verify\` and \`python3 scripts/ship.py push\`, then start this wait again. Ask the user instead if the log does not explain the failure or the fix would change what the PR does."
}

deadline=$((SECONDS + timeout_minutes * 60))

while true; do
  # mergeable flips to UNKNOWN while GitHub recomputes merge state; only CONFLICTING is final.
  if pr_fields=$(gh pr view "$pr_number" --json state,mergeable,headRefOid,baseRefName,headRefName \
    --jq '[.state, .mergeable, .headRefOid, .baseRefName, .headRefName] | @tsv' 2>&1); then
    IFS=$'\t' read -r pr_state mergeable head_sha base_branch head_branch <<<"$pr_fields"
    case "$pr_state" in
      MERGED) finish merged 3 ;;
      CLOSED) finish closed 4 ;;
    esac
    # For a while after a push, GitHub's API still describes the previous commit.
    pushed_sha=$(git ls-remote origin "refs/heads/$head_branch" 2>/dev/null | cut -f1)
    if [[ -n "$pushed_sha" && "$pushed_sha" != "$head_sha" ]] && ((SECONDS < deadline)); then
      sleep "$poll_seconds"
      continue
    fi
    if [[ "$mergeable" == "CONFLICTING" ]]; then
      finish conflicting 5 "CI cannot start until PR #$pr_number stops conflicting with its base. Run \`git fetch origin && git merge origin/$base_branch\`, resolve the conflicts, run \`python3 scripts/ship.py verify\` and \`python3 scripts/ship.py push\`, then start this wait again. Tell the user if the conflicts change what the PR does."
    fi
  else
    echo "gh pr view failed, retrying: $pr_fields" >&2
  fi

  # Before the first workflow registers, `gh pr checks` errors with "no checks reported";
  # treat that the same as pending.
  checks=$(gh pr checks "$pr_number" --json name,bucket,link \
    --jq '.[] | [.bucket, .name, .link] | @tsv' 2>/dev/null || true)

  if [[ -n "$checks" ]]; then
    failed=$(awk -F'\t' '$1 == "fail"' <<<"$checks")
    cancelled=$(awk -F'\t' '$1 == "cancel"' <<<"$checks")
    pending=$(awk -F'\t' '$1 == "pending"' <<<"$checks")

    if [[ -z "$pending" ]]; then
      echo "PR #$pr_number at ${head_sha:-unknown}"
      if [[ -n "$failed" ]]; then
        if only_setup_failed "$failed" && rerun_once "it failed while setting up" "$failed"; then
          sleep "$poll_seconds"
          continue
        fi
        report_failures "$failed"
      fi
      if [[ -n "$cancelled" ]]; then
        if rerun_once "it was cancelled" "$cancelled"; then
          sleep "$poll_seconds"
          continue
        fi
        awk -F'\t' '{print "cancelled: " $2 " " $3}' <<<"$cancelled"
        finish cancelled 2 "tell the user. The rerun was cancelled too, so check https://www.githubstatus.com."
      fi
      rm -f "$failures_file"
      finish green 0
    fi
  fi

  if ((SECONDS >= deadline)); then
    echo "PR #$pr_number still pending after ${timeout_minutes}m:"
    awk -F'\t' '$1 == "pending" {print "pending: " $2}' <<<"$checks"
    finish timeout 6 "tell the user which checks are stuck."
  fi
  sleep "$poll_seconds"
done
