#!/usr/bin/env bash
# The tests that need a database: a throwaway PostGIS, migrated by the pinned
# viafrei-database image (database.pin), and `go test -tags integration`.
#
#   scripts/integration.sh
#
# Needs Docker. Uses no database of yours: the container is its own, on a free
# port of this host, and is removed at the end.
set -euo pipefail
cd "$(dirname "$0")/.."
postgis=mirror.gcr.io/postgis/postgis:16-3.4@sha256:44126d872ac91993766c341e369c539e8196614321765d36a6f1bab0419a5fa5
database=$(sed -n 's/^image=//p' database.pin)
head=$(sed -n 's/^schema-head=//p' database.pin)
[[ $database =~ ^ghcr\.io/mavrovde/viafrei-database:[0-9.]+@sha256:[0-9a-f]{64}$ && $head =~ ^[0-9]+$ ]] || { echo "database.pin names no image by digest, or no schema head" >&2; exit 2; }

name="viafrei-translator-pgtest-$$"
trap 'docker rm -f -v "$name" > /dev/null 2>&1 || true; docker network rm "$name" > /dev/null 2>&1 || true' EXIT
docker network create "$name" > /dev/null
docker run -d --name "$name" --network "$name" -e POSTGRES_PASSWORD=ci -e POSTGRES_DB=viafrei -p 127.0.0.1::5432 "$postgis" > /dev/null
# Over TCP: while the image sets itself up, its server listens on the socket alone.
for _ in $(seq 120); do
  if docker exec "$name" pg_isready -h 127.0.0.1 -U postgres -d viafrei > /dev/null 2>&1; then break; fi
  sleep 0.5
done
docker exec "$name" pg_isready -h 127.0.0.1 -U postgres -d viafrei
docker run --rm --network "$name" -e DATABASE_URL="postgresql://postgres:ci@$name:5432/viafrei" "$database" migrate
got=$(docker run --rm --network "$name" -e DATABASE_URL="postgresql://postgres:ci@$name:5432/viafrei" "$database" head)
[[ $got == *"READY $head"* ]] || { echo "the schema is '$got', database.pin says $head" >&2; exit 1; }
port=$(docker port "$name" 5432/tcp | head -n 1)
PGTEST_OWNER_URL="postgresql://postgres:ci@$port/viafrei" go test -race -count=1 -p 1 -tags integration ./internal/adapters/readstore ./internal/adapters/translatestore "$@"
