#!/usr/bin/env bash
# May everybody see this image: no secret, no private host, address or name in
# its files, its labels and settings, and its history, and the licence texts in
# it (image_public.py says what is looked for)?
#
#   scripts/image-public.sh <image>
#
# The image must be on this machine. Its container is created, never started.
set -euo pipefail
image=${1:?usage: image-public.sh <image>}
root=$(cd "$(dirname "$0")/.." && pwd)
name="viafrei-translator-public-$$"
trap 'docker rm -f "$name" > /dev/null 2>&1 || true' EXIT
st=0
{ docker image inspect "$image" && docker history --no-trunc --format '{{.CreatedBy}} {{.Comment}}' "$image"; } | python3 "$root/scripts/image_public.py" text || st=1
docker create --name "$name" "$image" > /dev/null
docker export "$name" | python3 "$root/scripts/image_public.py" files || st=1
exit "$st"
