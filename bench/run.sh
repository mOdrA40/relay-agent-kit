#!/bin/sh
set -eu
export TESTCONTAINERS_RYUK_DISABLED=true
export RELAY_BENCH=1
go test -tags=integration -run '^TestK6Benchmark$' -count=1 -timeout=25m -v ./cmd/relay-admin
