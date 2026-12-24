#!/usr/bin/env bash
# One part of models/models.json: the models of some routes, to build and smoke
# an image that holds only these. CI does so for every part side by side,
# because all models together take too long for one job.
#
#   scripts/models-part.sh <part> <of how many>     prints the smaller list
#
# Every model is in at least one part; a route through English brings the model
# from German to English along. Exit 2 when the part is no part.
set -euo pipefail
part=${1:?usage: models-part.sh <part> <of how many>}
of=${2:?usage: models-part.sh <part> <of how many>}
if [[ ! $part =~ ^[1-9][0-9]?$ || ! $of =~ ^[1-9][0-9]?$ ]] || (( part > of )); then
  echo "models-part: $part is no part of $of" >&2
  exit 2
fi
jq --argjson part "$part" --argjson of "$of" '
  .models as $all
  | def mine: to_entries | map(select(.key % $of == $part - 1) | .value);
    ([$all | keys[] | select($all[.].src == "de")] | mine) as $direct
  | ([$all | keys[] | select($all[.].src == "en")] | mine) as $through
  | ($direct + $through
     + (if $through == [] then [] else [$all | keys[] | select($all[.].src == "de" and $all[.].tgt == "en")] end)) as $names
  | if $names == [] then error("part \($part) of \($of) holds no model") else . end
  | .models = ($all | with_entries(select(.key as $k | $names | index($k))))
' "$(dirname "$0")/../models/models.json"
