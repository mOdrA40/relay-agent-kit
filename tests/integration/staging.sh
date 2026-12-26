#!/bin/sh
# Standalone rehearsal using the same release build and database pin as CI.
set -eu
export MSYS_NO_PATHCONV=1
pg=$(awk '$1 == "image:" && $2 ~ /^postgres:.*@sha256:/ {print $2}' compose.yaml)
test -n "$pg"
suffix=$(openssl rand -hex 16)
image="relaytest${suffix:?}-release:local"
api=''
cleanup_release() {
  if test -n "$api"; then docker container rm "$api" >/dev/null; fi
  if docker image inspect "$image" >/dev/null 2>&1; then
    docker image rm --no-prune "$image" >/dev/null
  fi
}
trap cleanup_release EXIT
docker build -q -t "$image" . >/dev/null
api=$(docker create --network none "$image")
sh tests/integration/m8-tls.sh "$api" "$pg" "${1:-staging}"
