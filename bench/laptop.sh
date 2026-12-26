#!/usr/bin/env bash
# Sourced only by the disposable internal integration fixture.
[[ $RELAY_SETUP_OCTET == 85 && $PWD == "$tmp/src" ]]
printf 'billing\n' | ops cert
printf '[%s,%s]\n' "$orders" "$billing" > "$state/services.json"
apply
bash examples/internal/receiver.sh orders "$tenant" 172.30.85.10
bash examples/internal/receiver.sh billing "$tenant" 172.30.85.11
containers=("$project-api-1" "$project-worker-1" "$project-postgres-1" "$project-orders" "$project-billing" "$project-orders-db" "$project-billing-db")
pg() {
  docker exec "$project-postgres-1" psql -XAtqw -U postgres -d relay -v ON_ERROR_STOP=1 -c "$1" | tr -d '\r'
}
active="state IN ('pending','retry_wait','in_flight')"
endpoint_id() {
  local id
  id=$(awk -v t="$tenant" -v h="$1.relay.internal" '$1==t && $2==h {print $3}' "$state/current/routes" | tr -d '\r')
  [[ $id =~ ^[a-f0-9-]{36}$ ]] || return 1
  echo "$id"
}
orders_id=$(endpoint_id orders)
billing_id=$(endpoint_id billing)
[[ $orders_id != "$billing_id" ]]
sample_cap() {
  local counts busy waiting billing_busy
  counts=$(pg "SELECT count(*) FILTER (WHERE endpoint_id='$orders_id' AND state='in_flight'),
    count(*) FILTER (WHERE endpoint_id='$orders_id' AND state='pending' AND next_attempt_at<=now()),
    count(*) FILTER (WHERE endpoint_id='$billing_id' AND state='in_flight')
    FROM deliveries WHERE tenant_id='$tenant' AND $active")
  IFS='|' read -r busy waiting billing_busy <<< "$counts"
  echo "orders_in_flight=$busy orders_due_pending=$waiting billing_in_flight=$billing_busy"
  (( busy <= 28 && billing_busy <= 28 && busy + billing_busy <= 32 )) || { echo 'worker slot limit exceeded' >&2; exit 1; }
  if (( busy == 28 && waiting > 0 )); then saturated=yes; fi
}
sample() {
  pg "SELECT 'queue active='||count(*)||' waiting='||count(*) FILTER (WHERE state!='in_flight')||
    ' oldest_due_ms='||coalesce(round(1000*extract(epoch FROM now()-min(next_attempt_at) FILTER (WHERE state!='in_flight' AND next_attempt_at<=now()))),0)||
    ' connections='||(SELECT count(*) FROM pg_stat_activity WHERE datname='relay')
    FROM deliveries WHERE tenant_id='$tenant' AND $active"
  docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' "${containers[@]}" | sed "s/^$project-//"
}
drain() {
  local start=$SECONDS
  while [[ $(pg "SELECT count(*) FROM deliveries WHERE tenant_id='$tenant' AND $active") != 0 ]]; do
    if (( SECONDS-start >= 90 )); then echo 'drain timeout' >&2; exit 1; fi
    sleep 0.5
  done
  echo "observed_drain_s=$((SECONDS-start))"
}
phase() {
  local label=$1 count=$2 fanout=$3
  local where="e.tenant_id='$tenant' AND e.idempotency_key LIKE '$label-%'"
  local join="FROM events e JOIN deliveries d ON d.tenant_id=e.tenant_id AND d.event_id=e.id WHERE $where"
  test "$(pg "SELECT count(*) FROM events e WHERE $where AND initial_delivery_count=$fanout")" = "$count"
  test "$(pg "SELECT count(*) $join AND d.state='succeeded'")" = "$((count*fanout))"
  echo "$label delivery_ms_p50_p95_p99|retries|stored_body_bytes_avg|tail_ms_after_last_event"
  pg "SELECT percentile_disc(ARRAY[0.5,0.95,0.99]) WITHIN GROUP
      (ORDER BY round(extract(epoch FROM d.terminal_at-e.created_at)*1000)),
      sum(d.attempt_count-1),round(avg(octet_length(e.body))),
      round(extract(epoch FROM max(d.terminal_at)-max(e.created_at))*1000) $join"
}
receiver_latency() {
  local label=$1 name=$2 expected=$3 endpoint result n p95
  endpoint=$(endpoint_id "$name")
  result=$(pg "SELECT count(*),ceil(1000*extract(epoch FROM percentile_disc(0.95)
      WITHIN GROUP (ORDER BY d.terminal_at-e.created_at)))
    FROM events e JOIN deliveries d ON d.tenant_id=e.tenant_id AND d.event_id=e.id
    WHERE e.tenant_id='$tenant' AND e.idempotency_key LIKE '$label-%' AND d.endpoint_id='$endpoint' AND d.state='succeeded'")
  IFS='|' read -r n p95 <<< "$result"
  echo "profile=$label receiver=$name count=$n delivery_p95_ms=$p95"
  [[ $n == "$expected" && $p95 =~ ^[0-9]+$ ]]
  if [[ $label == mixed || $name == billing ]]; then
    (( p95 < 2000 )) || { echo 'normal delivery p95 reached 2s' >&2; exit 1; }
  fi
}
measure() {
  local label=$1 normal_rate=$2 normal_count=$3 slow_count=$4 slow_rate=${5:-8} slow_label=${6:-slow}
  local saturated=no
  echo "profile=$label"
  local normal slow='' rc=0
  ./load.exe payment.batch "$label" "$normal_rate" "$normal_count" 2 > "../$label" &
  normal=$!
  if (( slow_count )); then
    ./load.exe payment.slow "$slow_label" "$slow_rate" "$slow_count" 1 > ../slow &
    slow=$!
  fi
  while kill -0 "$normal" 2>/dev/null; do
    if [[ $label == saturation ]]; then
      sample_cap
      sleep 0.25
    else
      sample
    fi
  done
  wait "$normal" || rc=1
  cat "../$label"
  if [[ -n $slow ]]; then
    wait "$slow" || rc=1
    cat ../slow
  fi
  test "$rc" = 0
  drain
  phase "$label" "$normal_count" 2
  if (( slow_count )); then
    phase "$slow_label" "$slow_count" 1
    test "$(pg "SELECT count(*) FROM deliveries d JOIN events e ON e.tenant_id=d.tenant_id AND e.id=d.event_id
      WHERE e.tenant_id='$tenant' AND e.event_type='payment.slow' AND e.idempotency_key LIKE '$slow_label-%'
      AND d.terminal_at-e.created_at >= interval '3 seconds'")" = "$slow_count"
    receiver_latency "$label" orders "$normal_count"
    receiver_latency "$label" billing "$normal_count"
  fi
  if [[ $label == saturation && $saturated != yes ]]; then
    echo 'no sample with 28 orders slots occupied and additional due orders' >&2
    exit 1
  fi
}
reconcile() {
  local name endpoint table
  test "$(pg "SELECT count(*) FROM events WHERE tenant_id='$tenant'")" = "$1"
  test "$(pg "SELECT count(*) FROM deliveries WHERE tenant_id='$tenant'")" = "$2"
  for name in orders billing; do
    endpoint=$(endpoint_id "$name")
    pg "SELECT event_id FROM deliveries WHERE tenant_id='$tenant' AND endpoint_id='$endpoint' ORDER BY event_id" > ../expected
    for table in inbox effects; do
      docker exec "$project-$name-db" psql -XAtqw -U postgres -v ON_ERROR_STOP=1 -c "SELECT event_id FROM $table ORDER BY event_id" | tr -d '\r' > ../actual
      cmp ../expected ../actual
    done
    echo "$name matched_ids=$(wc -l < ../expected)"
  done
  docker inspect --format '{{.State.Running}} {{.State.OOMKilled}} {{.RestartCount}}' "${containers[@]}" | tr -d '\r' > ../health
  test "$(grep -cx 'true false 0' ../health)" = 7
  echo "reconciled $1 events, $2 deliveries, no backlog, OOM or restart"
}
docker info --format 'cpus={{.NCPU}} memory={{.MemTotal}}'
pg "SELECT version(),current_setting('fsync'),current_setting('synchronous_commit')"
./load.exe payment.batch warm 5 50 2
drain
phase warm 50 2
measure normal 10 600 0
measure mixed 2 60 240
reconcile 950 1660
# Leave room for the whole burst within one UTC quota window, without
# changing admission counters or waiting on the host's local minute.
used=$(pg "SELECT coalesce(sum(accepted_count),0) FROM tenant_admission
  WHERE tenant_id='$tenant' AND minute_start=date_trunc('minute',now(),'UTC')")
if (( used + 192 > 1000 )); then
  pg "SELECT pg_sleep(61-extract(second FROM clock_timestamp()))"
fi
measure saturation 2 24 168 14 overload
reconcile 1142 1876
