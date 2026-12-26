#!/bin/sh
# Simulate an interrupted test runner. No database process or network required.
set -eu
export MSYS_NO_PATHCONV=1
image=$(awk '$1 == "image:" && $2 ~ /^postgres:.*@sha256:/ {print $2}' compose.yaml)
other=$(openssl rand -hex 16)
sentinel=$(docker create --network none --label "relay.test.run=${other:?}" "$image")
trap 'docker container rm -v "$sentinel" >/dev/null' EXIT
for expected in 0 17; do
  status=0
  result=$(sh tests/integration/with-cleanup.sh sh -ec '
    id=$(docker create --network none --label "relay.test.run=$RELAY_TEST_RUN_ID" "$1")
    docker inspect --format "{{.Id}} {{(index .Mounts 0).Name}}" "$id"
    exit "$2"
  ' fixture "$image" "$expected") || status=$?
  test "$status" = "$expected"
  set -- $(printf '%s' "$result" | tr -d '\r')
  test "$#" = 2
  if docker container inspect "$1" >/dev/null 2>&1 || docker volume inspect "$2" >/dev/null 2>&1; then
    echo 'Test container or anonymous volume survived cleanup' >&2
    exit 1
  fi
  docker container inspect "$sentinel" >/dev/null
done
echo 'Success and failure cleanup isolated to the current run'
