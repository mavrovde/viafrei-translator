#!/usr/bin/env bash
# Did CI and Security pass on a commit?
#
#   gh api --paginate --slurp "repos/<repo>/actions/runs?head_sha=<sha>&per_page=100" \
#     | scripts/ci-gate.sh <sha> <owner/name>
#
# Only a run counts that is of .github/workflows/ci.yml or security.yml, on
# this commit, started by a push to main of this repository. A run of the same
# name from a fork, a pull request or another workflow is no evidence. The
# newest run of each workflow decides.
# Exit 0: both succeeded. 1: not both, or not yet. 2: the input is no answer of
# the API, or the arguments are wrong.
set -uo pipefail
sha="${1:-}"
repo="${2:-}"
[[ $sha =~ ^[0-9a-f]{40}$ && $repo == */* ]] || { echo "usage: ci-gate.sh <sha> <owner/name> < runs.json" >&2; exit 2; }
runs="$(cat)"
for workflow in ci security; do
  got="$(jq -er --arg sha "$sha" --arg repo "$repo" --arg path ".github/workflows/$workflow.yml" '
    [.[].workflow_runs[] | select(.path == $path and .head_sha == $sha and .event == "push" and .head_branch == "main"
      and .head_repository.full_name == $repo)] | sort_by(.run_number) | last
    | if . == null then "no run" else .conclusion // .status end' <<< "$runs" 2>/dev/null)" \
    || { echo "ci-gate: the input is not the API's list of runs" >&2; exit 2; }
  if [[ $got != success ]]; then
    echo "ci-gate: $workflow.yml on $sha: $got"
    exit 1
  fi
done
echo "ci-gate: CI and Security succeeded on $sha"
