#!/usr/bin/env bash
# The release converts the models in seven parts, each an image for amd64 alone,
# and puts them into the image for amd64 and arm64 by their digests (release.yml,
# jobs convert and publish). This proves that such a part serves both platforms:
# seven small images in the same form go to a registry on this machine and take
# the place of the stages part-1 to part-7 of the real models/Dockerfile. No
# model is fetched and nothing leaves the machine. Needs Docker with buildx.
set -euo pipefail
port=${PORT:-5917}
registry_image=registry:3@sha256:b16f50434f3fc0f545c4b340b166b0d80f229c027859729bff1407396d006586
root=$(cd "$(dirname "$0")/.." && pwd)
name=parts-image-test-$$
work=$(mktemp -d)
end() {
  docker buildx rm "$name" > /dev/null 2>&1 || true
  docker rm -fv "$name" > /dev/null 2>&1 || true
  rm -rf "$work"
}
trap end EXIT

# Both on the machine's own network, so that "localhost" is the same for both.
docker run -d --name "$name" --network host -e "REGISTRY_HTTP_ADDR=127.0.0.1:$port" "$registry_image" > /dev/null
docker buildx create --name "$name" --driver docker-container --driver-opt network=host > /dev/null

contexts=(--build-context "papers=$root")
for n in 1 2 3 4 5 6 7; do
  mkdir "$work/$n"
  echo "part $n" > "$work/$n/part-$n.txt"
  # As the stage `part`: the models, and the credits, which do not go into the models of the whole.
  printf 'FROM scratch\nCOPY part-*.txt /models/\nCOPY part-*.txt /licenses/\n' > "$work/$n/Dockerfile"
  docker buildx build --quiet --builder "$name" --platform linux/amd64 --provenance=false --sbom=false \
    --output "type=image,name=localhost:$port/part,push-by-digest=true,name-canonical=true,push=true" \
    --metadata-file "$work/$n.json" "$work/$n" > /dev/null
  # One manifest and no index, as the release's parts are.
  jq -e '."containerimage.descriptor".mediaType | test("manifest.v1|manifest.v2")' "$work/$n.json" > /dev/null \
    || { echo "parts-image: part $n is not a single manifest" >&2; exit 1; }
  digest=$(jq -r '."containerimage.digest"' "$work/$n.json")
  [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "parts-image: part $n has no digest" >&2; exit 1; }
  contexts+=(--build-context "part-$n=docker-image://localhost:$port/part@$digest")
done

docker buildx build --quiet --builder "$name" --platform linux/amd64,linux/arm64 --provenance=false --target converted \
  "${contexts[@]}" --output "type=local,dest=$work/out" "$root/models" > /dev/null
for platform in linux_amd64 linux_arm64; do
  [[ $(find "$work/out/$platform" -type f | wc -l) -eq 7 ]] || { echo "parts-image: $platform holds more than the seven parts" >&2; exit 1; }
  for n in 1 2 3 4 5 6 7; do
    [[ $(cat "$work/out/$platform/part-$n.txt") == "part $n" ]] || { echo "parts-image: $platform lacks part $n" >&2; exit 1; }
  done
done
echo "✓ seven parts built for amd64 alone are in the stage of both platforms"
