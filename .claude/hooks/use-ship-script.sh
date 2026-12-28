#!/usr/bin/env bash
set -euo pipefail

command=$(jq -r '.tool_input.command // empty')
create='(^|[;&|("'"'"'])[[:space:]]*gh[[:space:]]+pr[[:space:]]+create([[:space:]]|$)'
other_repo='(-R|--repo)[[:space:]=]'

if ! grep -qE "$create" <<<"$command" || grep -qE -- "$other_repo" <<<"$command"; then
  exit 0
fi

cat >&2 <<'MESSAGE'
Blocked: open pull requests in this repo with the ship script. Commit, then run:
  python3 scripts/ship.py verify
  python3 scripts/ship.py open-pr --title "A plain sentence" --notes <markdown file>
Add --base <parent-branch> to both for a stacked PR.
MESSAGE
exit 2
