#!/usr/bin/env bash
# Asks the published wheel of CTranslate2 and each of our builds for the same
# translations (compare.py). Runs in the image the model server is based on,
# with the repository as the working directory:
#
#   ctranslate2/compare.sh
#
# Reads converted/ (the models) and wheels/ (ours); writes run.json and report.md
# into results/.
set -euo pipefail
mkdir -p results
builds=()
install() { # name, and the wheel to put in the published one's place
  python -m venv "/tmp/$1"
  "/tmp/$1/bin/pip" install -q --require-hashes --only-binary :all: -r ctranslate2/published.txt
  local sum=
  if [[ -n ${2:-} ]]; then
    "/tmp/$1/bin/pip" install -q --no-deps --force-reinstall "$2"
    sum=$(sha256sum "$2" | cut -d' ' -f1)
  fi
  [[ -z $sum ]] || builds+=("$1=$sum") # the result names the wheel it is about
}
install published
if [[ $(uname -m) == x86_64 ]]; then variants=(mkl onednn); else variants=(ruy); fi
for v in "${variants[@]}"; do
  found=(wheels/*+cpu."$v".*.whl)
  [[ ${#found[@]} -eq 1 && -f ${found[0]} ]] || { echo "compare: expected one wheel of $v, found ${found[*]}" >&2; exit 1; }
  install "$v" "${found[0]}"
done
python ctranslate2/compare.py run "${builds[@]}"
python ctranslate2/compare.py report > results/report.md
