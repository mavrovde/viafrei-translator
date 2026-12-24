#!/usr/bin/env bash
# Does the service's image run as it is deployed (read-only, no capability, no
# root) and answer?
#
#   scripts/image-smoke.sh <image> [<version>]
#
# Without a database: the reviewed tables alone translate. Exit 0 when every
# check holds. Removes its container.
set -euo pipefail
image=${1:?usage: image-smoke.sh <image> [<version>]}
version=${2:-}
name="viafrei-translator-smoke-$$"
trap 'docker rm -f "$name" > /dev/null 2>&1 || true' EXIT
fail() { echo "::error::image smoke: $*"; docker logs "$name" 2>&1 | tail -n 20; exit 1; }

got=$(docker run --rm "$image" version)
[[ -z $version || $got == *"\"version\":\"$version\""* ]] || fail "the image says $got, not version $version"
docker run -d --name "$name" --read-only --cap-drop ALL --security-opt no-new-privileges \
  -p 127.0.0.1::8080 -p 127.0.0.1::8082 "$image" > /dev/null
[[ $(docker inspect -f '{{.Config.User}}' "$name") == nonroot:nonroot ]] || fail "the image does not run as nonroot"
api="http://$(docker port "$name" 8080/tcp | head -n 1)"
ops="http://$(docker port "$name" 8082/tcp | head -n 1)"
for _ in $(seq 50); do
  if curl -fsS "$ops/readyz" > /dev/null 2>&1; then break; fi
  sleep 0.2
done
curl -fsS "$ops/readyz" | grep '"status":"ready"' > /dev/null || fail "not ready"
docker exec "$name" /app healthcheck || fail "the healthcheck verb fails"
body='{"lang":"en","texts":[{"id":"1","text":"Stau.","kind":"message","authors":["smoke"]}]}'
curl -fsS -d "$body" "$api/v1/translate" | grep '"state":"done"' > /dev/null || fail "Stau. is not translated"
curl -fsS "$api/v1/landings" | grep '"all":true' > /dev/null || fail "no landings"
curl -fsS "$ops/metrics" | grep 'translator_texts_total{lang="en",state="done"} 1' > /dev/null || fail "no metrics"
docker stop -t 10 "$name" > /dev/null
[[ $(docker inspect -f '{{.State.ExitCode}}' "$name") == 0 ]] || fail "it does not stop cleanly"
echo "image smoke: $image runs, answers and stops"
