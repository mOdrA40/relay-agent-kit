#!/bin/sh
set -eu
export RELAY_BENCH=1
set -- go test -tags=integration -run '^TestK6Benchmark$' -count=1 -timeout=45m -v ./cmd/relay-admin
# The Windows sizing driver owns cleanup outside its CLI-free tools image.
if command -v docker >/dev/null 2>&1; then
  exec sh tests/integration/with-cleanup.sh "$@"
fi
export TESTCONTAINERS_RYUK_DISABLED=true
exec "$@"
