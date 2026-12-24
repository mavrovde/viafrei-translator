#!/usr/bin/env bash
# The same texts through two images of the model server, before the new one takes
# the old one's place (compare_images.py says what is compared).
#
#   scripts/compare-images.sh <old image> <new image> > report.md
#
# Both must be on this machine already: nothing is pulled and nothing is pushed.
# Each container gets one CPU, 1024 MiB and no network. Run it on the kind of
# processor the image is for: CTranslate2 takes other paths on another one, and an
# emulated one says nothing. Removes its containers.
set -euo pipefail
cd "$(dirname "$0")/.."
old=${1:?usage: compare-images.sh <old image> <new image>}
new=${2:?usage: compare-images.sh <old image> <new image>}
trap 'docker rm -f viafrei-compare-old viafrei-compare-new > /dev/null 2>&1 || true' EXIT
start() { # container, image
  local container=$1 image=$2
  docker run -d --pull never --name "$container" --network none --read-only --tmpfs /tmp --cap-drop ALL \
    --security-opt no-new-privileges --cpus 1 --memory 1024m --memory-swap 1024m "$image" > /dev/null
}
host=$(docker version -f '{{.Server.Arch}}')
for image in "$old" "$new"; do
  arch=$(docker image inspect -f '{{.Architecture}}' "$image")
  [[ $arch == "$host" ]] || { echo "compare-images: $image is for $arch, this machine is $host" >&2; exit 2; }
done
start viafrei-compare-old "$old"
start viafrei-compare-new "$new"
version() {
  local container=$1
  docker exec "$container" python -c 'import ctranslate2; print(ctranslate2.__version__)'
}
processor=$(docker exec viafrei-compare-old sed -n '/^model name/{s/.*: //p;q;}' /proc/cpuinfo)
ABOUT="CTranslate2 $(version viafrei-compare-old) (old) and $(version viafrei-compare-new) (new), linux/$host, one CPU each, on ${processor:-an unnamed processor}."
export ABOUT
python3 scripts/compare_images.py
