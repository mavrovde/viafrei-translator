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
  local name=$1 wheel=${2:-} sum=
  local python="/opt/builds/$name/bin/python"
  python -m venv "/opt/builds/$name"
  "$python" -m pip install -q --require-hashes --only-binary :all: -r ctranslate2/published.txt
  [[ -n $wheel ]] || return 0
  "$python" -m pip install -q --no-deps --force-reinstall "$wheel"
  sum=$(sha256sum "$wheel" | cut -d' ' -f1)
  builds+=("$name=$sum") # the result names the wheel it is about
}
install published
if [[ $(uname -m) == x86_64 ]]; then variants=(mkl onednn); else variants=(ruy); fi
for v in "${variants[@]}"; do
  found=(wheels/*+cpu."$v".*.whl)
  [[ ${#found[@]} -eq 1 && -f ${found[0]} ]] || { echo "compare: expected one wheel of $v, found ${found[*]}" >&2; exit 1; }
  install "$v" "${found[0]}"
done
# A run that did not finish has a report too, and stays red.
st=0
python ctranslate2/compare.py run "${builds[@]}" || st=$?
python ctranslate2/compare.py report > results/report.md
exit "$st"
