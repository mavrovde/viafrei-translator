#!/usr/bin/env bash
# One commit of a repository, without its history and submodules.
#
#   fetch.sh <url> <commit> <directory>
#
# Git checks the content against the commit's id, so the id is the checksum.
set -euo pipefail
git init -q "$3"
git -C "$3" fetch -q --depth 1 "$1" "$2"
git -C "$3" checkout -q FETCH_HEAD
[[ $(git -C "$3" rev-parse HEAD) == "$2" ]] || { echo "fetch: $1 gave another commit than $2" >&2; exit 1; }
