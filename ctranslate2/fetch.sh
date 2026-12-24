#!/usr/bin/env bash
# One commit of a repository, without its history and submodules.
#
#   fetch.sh <url> <commit> <directory>
#
# Git checks the content against the commit's id, so the id is the checksum.
set -euo pipefail
url=$1 commit=$2 directory=$3
git init -q "$directory"
git -C "$directory" fetch -q --depth 1 "$url" "$commit"
git -C "$directory" checkout -q FETCH_HEAD
[[ $(git -C "$directory" rev-parse HEAD) == "$commit" ]] || { echo "fetch: $url gave another commit than $commit" >&2; exit 1; }
