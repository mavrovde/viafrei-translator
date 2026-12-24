#!/usr/bin/env bash
# What changed since the move in the files this repository's first code came
# from (moved.txt)?
#
#   scripts/moved-since.sh <checkout of the source> [<ref>] [--patch] [--list <file>]
#
# The checkout is only read (git diff). It must hold one of the commits the list
# names, which says which source it is. --list names another list of the same
# form than moved.txt. Prints each source path that
# changed between that commit and <ref> (default origin/main), with the path
# here; --patch prints the changes too. Exit 0: nothing changed. 1: something
# did, to be carried over by hand. 2: could not tell.
set -euo pipefail
from=${1:?usage: moved-since.sh <checkout of the source> [<ref>] [--patch] [--list <file>]}
ref=origin/main patch=
list="$(cd "$(dirname "$0")/.." && pwd)/moved.txt"
shift
while (( $# > 0 )); do
  case $1 in
    --patch) patch=1 ;;
    --list) list=${2:?--list names no file}; shift ;;
    *) ref=$1 ;;
  esac
  shift
done
[[ -r $list ]] || { echo "moved-since: cannot read $list" >&2; exit 2; }
git -C "$from" rev-parse --verify --quiet "$ref^{commit}" > /dev/null || { echo "moved-since: $from has no $ref" >&2; exit 2; }
source='' commit=''
while read -r word name sha; do
  if [[ $word == commit ]] && git -C "$from" cat-file -e "$sha^{commit}" 2> /dev/null; then source=$name commit=$sha; fi
done < "$list"
[[ -n $source ]] || { echo "moved-since: $from holds none of the commits of $list" >&2; exit 2; }
echo "$source, ${commit:0:12}..$(git -C "$from" rev-parse --short=12 "$ref")"
changed=0
while read -r how name there here; do
  [[ $how == same || $how == part ]] && [[ $name == "$source" ]] || continue
  stat=$(git -C "$from" diff --stat "$commit" "$ref" -- "$there")
  [[ -n $stat ]] || continue
  changed=1
  printf '\n%s -> %s (%s)\n%s\n' "$there" "$here" "$how" "$stat"
  if [[ -n $patch ]]; then git -C "$from" --no-pager diff --no-color "$commit" "$ref" -- "$there"; fi
done < "$list"
[[ $changed == 1 ]] || echo "nothing changed"
exit "$changed"
