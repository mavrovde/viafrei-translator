#!/usr/bin/env bash
# Does the model server's image load its models and translate along every route
# (models/smoke.py, inside the container)?
#
#   scripts/models-smoke.sh <image>
#
# The container has no network: what it needs is in the image. Removes it.
set -euo pipefail
image=${1:?usage: models-smoke.sh <image>}
name="viafrei-translator-models-smoke-$$"
trap 'docker rm -f "$name" > /dev/null 2>&1 || true' EXIT
docker run -d --name "$name" --network none --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges "$image" > /dev/null
docker exec "$name" python /app/smoke.py || { docker logs "$name" 2>&1 | tail -n 20; exit 1; }
