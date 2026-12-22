#!/bin/sh
# Standalone rehearsal using the same release build and database pin as CI.
set -eu
export MSYS_NO_PATHCONV=1
pg=$(awk '$1 == "image:" && $2 ~ /^postgres:.*@sha256:/ {print $2}' compose.yaml)
test -n "$pg"
image=$(docker build -q .)
api=$(docker create --network none "$image")
trap 'docker container rm "$api" >/dev/null' EXIT
sh tests/integration/m8-tls.sh "$api" "$pg" "${1:-staging}"
