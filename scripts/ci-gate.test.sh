#!/usr/bin/env bash
# Self-test of ci-gate.sh with made-up answers of the API.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2
sha=$(printf 'a%.0s' {1..40})
other=$(printf 'b%.0s' {1..40})
bad=0 n=0
run() { # workflow, conclusion, number, event, branch, repository, sha
  printf '{"path":".github/workflows/%s.yml","conclusion":%s,"status":"in_progress","run_number":%s,"event":"%s","head_branch":"%s","head_repository":{"full_name":"%s"},"head_sha":"%s"}' \
    "$1" "$2" "${3:-1}" "${4:-push}" "${5:-main}" "${6:-o/r}" "${7:-$sha}"
}
expect() { # exit, input
  local got
  n=$((n + 1))
  printf '%s' "$2" | bash scripts/ci-gate.sh "$sha" o/r > /dev/null 2>&1
  got=$?
  [[ $got == "$1" ]] || { echo "FAIL: exit $got, not $1: $2"; bad=$((bad + 1)); }
}
ok='"success"'
list() { local IFS=,; printf '[{"workflow_runs":[%s]}]' "$*"; }
expect 0 "$(list "$(run ci "$ok")" "$(run security "$ok")")"
expect 0 "[{\"workflow_runs\":[$(run ci "$ok")]},{\"workflow_runs\":[$(run security "$ok")]}]"
expect 1 "$(list "$(run ci "$ok")")"
expect 1 "$(list "$(run ci "$ok")" "$(run security '"failure"')")"
expect 1 "$(list "$(run ci null)" "$(run security "$ok")")"
expect 1 "$(list "$(run ci "$ok")" "$(run ci '"failure"' 2)" "$(run security "$ok")")"
expect 0 "$(list "$(run ci "$ok" 2)" "$(run ci '"failure"' 1)" "$(run security "$ok")")"
expect 1 "$(list "$(run ci "$ok" 1 pull_request)" "$(run security "$ok")")"
expect 1 "$(list "$(run ci "$ok" 1 push topic)" "$(run security "$ok")")"
expect 1 "$(list "$(run ci "$ok" 1 push main fork/r)" "$(run security "$ok")")"
expect 1 "$(list "$(run ci "$ok" 1 push main o/r "$other")" "$(run security "$ok")")"
expect 1 "$(list "$(run other "$ok")" "$(run security "$ok")")"
expect 2 '{"message":"Not Found"}'
expect 2 ''
echo "ci-gate: $((n - bad)) of $n cases hold"
[[ $bad == 0 ]]
