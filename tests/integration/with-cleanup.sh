#!/bin/sh
# Backstop for Go timeouts that bypass testing.T.Cleanup. Never adopt old runs.
set -eu
RELAY_TEST_RUN_ID=$(openssl rand -hex 16)
test "${#RELAY_TEST_RUN_ID}" -eq 32
export RELAY_TEST_RUN_ID TESTCONTAINERS_RYUK_DISABLED=true
cleanup_run() {
  ids=$(docker ps -aq --no-trunc --filter "label=relay.test.run=$RELAY_TEST_RUN_ID")
  for id in $ids; do
    # -v removes only anonymous volumes attached to this disposable container.
    docker container rm -fv "$id" >/dev/null
  done
}
trap cleanup_run EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
"$@"
