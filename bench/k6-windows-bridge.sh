#!/bin/sh
set -eu

# Exchange a single fixture run with the Windows driver. The directory is
# unique to this run and lives outside the committed benchmark results.
case "$1" in
  version)
    cat /exchange/version
    ;;
  run)
    test "$#" -eq 6
    test "$4" = --summary-export
    cp "$RELAY_BENCH_KEYS" /exchange/keys.json
    printf '%s\n' "$RELAY_BENCH_RATE" "$RELAY_BENCH_WARMUP" \
      "$RELAY_BENCH_DURATION" "$RELAY_BENCH_PAYLOAD" > /exchange/ready.tmp
    mv /exchange/ready.tmp /exchange/ready
    while [ ! -f /exchange/finished ]; do sleep 1; done
    test "$(cat /exchange/finished)" = 0
    cp /exchange/summary.json "$5"
    ;;
  *)
    exit 2
    ;;
esac
