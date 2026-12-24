#!/usr/bin/env bash
# Collect the licence texts of everything linked into a Go binary.
#
#   scripts/go-licences.sh <binary> <directory>
#
# The binary itself says what it holds (go version -m). For each module the
# licence, notice and patent files are copied from the module cache, and those
# of Go from its own tree. Exit 1 when a module has no licence file: the image's
# build stops there, so no image goes out without a text it owes.
set -euo pipefail
binary=${1:?usage: go-licences.sh <binary> <directory>}
out=${2:?usage: go-licences.sh <binary> <directory>}
collect() { # name, directory
  local found='' f
  for f in "$2"/LICEN[CS]E* "$2"/COPYING* "$2"/NOTICE* "$2"/PATENTS*; do
    [[ -f $f ]] || continue
    mkdir -p "$out/$1"
    install -m 0644 "$f" "$out/$1/"
    case ${f##*/} in
      LICEN* | COPYING*) found=1 ;;
      *) ;; # a notice or a patent file goes along but is no licence
    esac
  done
  [[ -n $found ]] || { echo "go-licences: $1 has no licence file in $2" >&2; exit 1; }
}
# Homebrew keeps Go's licence one directory above GOROOT.
goroot=$(go env GOROOT)
[[ -f $goroot/LICENSE ]] || goroot=${goroot%/libexec}
collect go "$goroot"
n=0
while read -r kind path version _; do
  [[ $kind == dep ]] || continue
  dir=$(go list -m -f '{{.Dir}}' "$path@$version")
  collect "$path" "$dir"
  n=$((n + 1))
done < <(go version -m "$binary")
(( n > 0 )) || { echo "go-licences: $binary names no module" >&2; exit 1; }
echo "licence texts of Go and $n modules in $out"
