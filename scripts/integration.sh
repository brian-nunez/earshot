#!/usr/bin/env bash
#
# Runs the integration-tagged Go tests against real services in Docker:
# Postgres for the server store, and MinIO as the S3-compatible bucket for
# the server end-to-end test. Each run starts fresh containers on free
# loopback ports and removes them on exit. Images are pinned in
# make/development.mk.
#
# Usage: scripts/integration.sh

set -euo pipefail

repository_root=$(cd "$(dirname "$0")/.." && pwd)
cd "$repository_root"

pinned() {
  awk -v name="$1" '$1 == name && ($2 == "?=" || $2 == ":=" || $2 == "=") { print $3; exit }' make/development.mk
}

containers=()
cleanup() {
  for id in "${containers[@]}"; do
    docker rm -f "$id" >/dev/null 2>&1 || true
  done
}
trap cleanup EXIT

# wait_for retries a readiness command for up to 60 seconds.
wait_for() {
  local name=$1 id=$2
  shift 2
  for _ in $(seq 1 120); do
    if "$@" >/dev/null 2>&1; then
      return 0
    fi
    # Waiting for a container is the one place a script polls.
    sleep 0.5
  done
  docker logs "$id" >&2
  echo "integration.sh: $name did not become ready" >&2
  exit 1
}

host_port() {
  docker port "$1" "$2/tcp" | head -n1 | sed 's/.*://'
}

pg=$(docker run -d -e POSTGRES_PASSWORD=earshot -p 127.0.0.1::5432 "$(pinned POSTGRES_IMAGE)")
containers+=("$pg")
minio=$(docker run -d -e MINIO_ROOT_USER=earshot -e MINIO_ROOT_PASSWORD=earshot-secret \
  -p 127.0.0.1::9000 "$(pinned MINIO_IMAGE)" server /data)
containers+=("$minio")

wait_for Postgres "$pg" docker exec "$pg" pg_isready -U postgres -h 127.0.0.1
minio_port=$(host_port "$minio" 9000)
wait_for MinIO "$minio" curl -fsS "http://127.0.0.1:$minio_port/minio/health/ready"

export EARSHOT_TEST_DATABASE_URL="postgres://postgres:earshot@127.0.0.1:$(host_port "$pg" 5432)/postgres?sslmode=disable"
export EARSHOT_TEST_S3_ENDPOINT="http://127.0.0.1:$minio_port"
export EARSHOT_TEST_S3_ACCESS_KEY_ID=earshot
export EARSHOT_TEST_S3_SECRET_ACCESS_KEY=earshot-secret
go test -race -count=1 -tags integration ./...
