#!/bin/sh
set -eu
# Run from the project root. A full matrix takes several hours.
for profile in ${RELAY_MATRIX_PROFILES:-normal slow fault}; do
  for rate in ${RELAY_MATRIX_RATES:-100 250 500 1000}; do
    for fanout in ${RELAY_MATRIX_FANOUTS:-1 5}; do
      for payload in ${RELAY_MATRIX_PAYLOADS:-1024 65536}; do
        for repeat in 1 2 3; do
          echo "Benchmark profile=$profile rate=$rate fanout=$fanout bytes=$payload repeat=$repeat"
          RELAY_BENCH_PROFILE="$profile" RELAY_BENCH_RATE="$rate" RELAY_BENCH_FANOUT="$fanout" \
            RELAY_BENCH_PAYLOAD="$payload" sh bench/run.sh
        done
      done
    done
  done
done
