#!/usr/bin/env bash
# Run an Atlas command against a throwaway PostgreSQL dev database that already
# has the extensions the models depend on.
#
# GORM cannot declare extensions, and Atlas Community rejects a desired schema
# or dev-database baseline that contains CREATE EXTENSION. Installing the
# extensions before Atlas connects keeps the models the source of truth for
# every index that uses them. The baseline migration creates the extensions in
# a hand-written statement for the same reason.
set -euo pipefail
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
if [[ $# -eq 0 ]]; then
  echo "Usage: bash scripts/atlas_dev.sh ATLAS_ARGS..." >&2
  exit 1
fi

extensions=(pg_trgm)
image="${ATLAS_DEV_IMAGE:-postgres:17}"
password="atlas-dev"
container="$(docker run --detach --rm --publish 127.0.0.1::5432 \
  --env POSTGRES_PASSWORD="$password" --env POSTGRES_DB=dev "$image")"
trap 'docker stop "$container" >/dev/null 2>&1 || true' EXIT

ready=false
for _ in $(seq 1 60); do
  # pg_isready over TCP succeeds only after the entrypoint's temporary
  # initialization server has stopped.
  if docker exec "$container" pg_isready --quiet --host 127.0.0.1 --username postgres --dbname dev; then
    ready=true
    break
  fi
  sleep 1
done
if [[ "$ready" != true ]]; then
  echo "Atlas dev database did not become ready" >&2
  exit 1
fi

for extension in "${extensions[@]}"; do
  docker exec "$container" psql --quiet --username postgres --dbname dev \
    --command "CREATE EXTENSION IF NOT EXISTS $extension SCHEMA public" >/dev/null
done

port="$(docker port "$container" 5432/tcp | head -n 1 | sed 's/.*://')"
export ATLAS_DEV_URL="postgres://postgres:$password@127.0.0.1:$port/dev?sslmode=disable&search_path=public"
atlas "$@"
