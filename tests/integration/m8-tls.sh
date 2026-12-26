#!/bin/sh
# Run release binaries with a second disposable PostgreSQL on isolated loopback.
set -eu
export MSYS_NO_PATHCONV=1
api=$1
pg_image=$2
mode=$3
case "$mode" in staging|recovery) ;; *) exit 2 ;; esac
suffix=$(openssl rand -hex 16)
stage_image="relaytest${suffix:?}-staging:local"
stage=''
tls=''
monitor=''
cleanup_staging() {
  if test -n "$monitor"; then docker stop -t 3 "$monitor" >/dev/null 2>&1 || true; fi
  if test -n "$tls"; then docker stop -t 1 "$tls" >/dev/null 2>&1 || true; fi
  if test -n "$stage"; then docker container rm "$stage" >/dev/null; fi
  if docker image inspect "$stage_image" >/dev/null 2>&1; then
    docker image rm --no-prune "$stage_image" >/dev/null
  fi
}
trap cleanup_staging EXIT
docker build -q --target staging-tests -t "$stage_image" . >/dev/null
stage=$(docker create --network none "$stage_image")
tls=$(docker run --rm -d --network none --user postgres --tmpfs /tmp:rw,exec,mode=1777 --entrypoint sleep "$pg_image" 300)
docker cp "$stage:/staging.test" - | docker exec -i "$tls" tar -xf - -C /tmp
for binary in relay-api relay-worker relay-admin; do
  docker cp "$api:/bin/$binary" - | docker exec -i "$tls" tar -xf - -C /tmp
done
docker exec -i "$tls" sh -eu <<'SH'
umask 077
cd /tmp
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=localhost \
  -addext subjectAltName=DNS:localhost -keyout server.key -out server.crt 2>/dev/null
initdb -D /tmp/pg --auth-local=trust --auth-host=scram-sha-256 >/dev/null
pg_ctl -D /tmp/pg -l /tmp/db.log -o "-k /tmp -c ssl=on -c ssl_cert_file=/tmp/server.crt -c ssl_key_file=/tmp/server.key" -w start
for role in relay_migrate relay_admin relay_api relay_worker; do
  password=$(openssl rand -hex 32)
  printf "CREATE ROLE %s LOGIN PASSWORD '%s';\n" "$role" "$password" | psql -Xq -h /tmp -v ON_ERROR_STOP=1
  printf 'postgres://%s:%s@localhost/postgres?sslmode=verify-full&sslrootcert=/tmp/server.crt\n' "$role" "$password" > "$role"
done
psql -Xq -h /tmp -v ON_ERROR_STOP=1 -c 'GRANT CREATE ON SCHEMA public TO relay_migrate'
export RELAY_ENV=production DATABASE_URL_FILE=/tmp/relay_migrate
if ./relay-admin migrate --local-grants; then exit 1; fi
sed 's/@localhost/@127.0.0.1/' relay_migrate > wrong-host
if DATABASE_URL_FILE=/tmp/wrong-host ./relay-admin migrate; then exit 1; fi
./relay-admin migrate
SH
docker exec -i "$tls" psql -Xq -h /tmp -U relay_migrate -d postgres -v ON_ERROR_STOP=1 <cmd/relay-admin/grants.sql
if test "$mode" = recovery; then
  root=$(cd deploy/monitoring && (pwd -W 2>/dev/null || pwd))
  monitor=$(docker run --rm -d --network "container:$tls" --read-only --cap-drop ALL \
    --tmpfs /prometheus:rw,mode=1777 --tmpfs /tmp:rw,mode=1777 -v "$root:/rules:ro" \
    "$(cat deploy/monitoring/image.txt)" --config.file=/rules/prometheus.yml \
    --storage.tsdb.path=/prometheus --web.listen-address=127.0.0.1:9092)
  for script in deploy/recovery/backup.sh deploy/recovery/restore.sh tests/integration/recovery.sh; do
    docker exec -i "$tls" sh -ec 'cat > "/tmp/$1"' sh "${script##*/}" <"$script"
  done
fi
docker exec -i "$tls" bash -eu -s -- "$mode" <<'SH'
umask 077
cd /tmp
export RELAY_ENV=production
DATABASE_URL_FILE=/tmp/relay_admin ./relay-admin tenant create synthetic >/dev/null
openssl rand -base64 32 > master
export RELAY_MASTER_KEY_B64_FILE=/tmp/master RELAY_MASTER_KEY_ID=fixture
export RELAY_EGRESS_DENY_CIDRS=192.0.2.0/24
expect_rejection() {
  status=0
  DATABASE_URL_FILE=/tmp/relay_api timeout 12 ./relay-api >rejection.log 2>&1 || status=$?
  test "$status" = 1
  grep -q 'API startup or shutdown failed' rejection.log
  if grep -Eq 'postgres(ql)?://|server.crt|/tmp/relay_api' rejection.log; then exit 1; fi
}
psql -Xq -h /tmp -v ON_ERROR_STOP=1 -c 'ALTER ROLE relay_api SET default_transaction_read_only=on'
expect_rejection
psql -Xq -h /tmp -v ON_ERROR_STOP=1 -c 'ALTER ROLE relay_api RESET default_transaction_read_only; ALTER ROLE relay_api SET synchronous_commit=off'
expect_rejection
psql -Xq -h /tmp -v ON_ERROR_STOP=1 -c 'ALTER ROLE relay_api RESET synchronous_commit; GRANT CREATE ON SCHEMA public TO relay_api'
expect_rejection
psql -Xq -h /tmp -v ON_ERROR_STOP=1 -c 'REVOKE CREATE ON SCHEMA public FROM relay_api; ALTER ROLE relay_api SET search_path=pg_catalog; ALTER ROLE relay_worker SET search_path=pg_catalog'
DATABASE_URL_FILE=/tmp/relay_api ./relay-api &
api=$!
export RELAY_METRICS_ADDR=127.0.0.1:9091
DATABASE_URL_FILE=/tmp/relay_worker ./relay-worker dispatch &
worker=$!
for verb in api worker; do
  case "$verb" in api) port=9090;; worker) port=9091;; esac
  tries=0
  until RELAY_METRICS_ADDR="127.0.0.1:$port" "./relay-$verb" readycheck >/dev/null 2>&1; do
    tries=$((tries+1))
    test "$tries" -lt 15 || exit 1
    sleep 1
  done
done
test "$(psql -XAt -h /tmp -c "SELECT count(DISTINCT a.usename) FROM pg_stat_activity a JOIN pg_stat_ssl s USING(pid) WHERE s.ssl AND a.usename IN ('relay_api','relay_worker')")" = 2
./relay-worker metricscheck
RELAY_METRICS_ADDR=127.0.0.1:9090 ./relay-api metricscheck
if [[ $1 == recovery ]]; then
  # Verify actual scrape data for the release processes before stopping dispatch.
  for series in relay_delivery_queue_stats_up relay_events_accepted_total; do
    found=0
    for attempt in {1..40}; do
      if timeout 3 bash -c '
        exec 3<>/dev/tcp/127.0.0.1/9092
        printf "GET /api/v1/query?query=%s HTTP/1.0\r\nHost: localhost\r\n\r\n" "$1" >&3
        cat <&3' bash "$series" > /tmp/query 2>/dev/null; then
        case "$series" in
          relay_delivery_queue_stats_up) grep -Eq '"job":"relay-worker".*"value":\[[^]]+,"1"\]' /tmp/query && found=1 ;;
          relay_events_accepted_total) grep -q '"job":"relay-api"' /tmp/query && found=1 ;;
        esac
      fi
      if [[ $found == 1 ]]; then break; fi
      sleep 1
    done
    test "$found" = 1 || { echo "Failed private scrape for $series" >&2; exit 1; }
  done
  echo 'Prometheus verified private release API and worker queue scrapes'
fi
kill -TERM "$worker"
wait "$worker"
# Only the test worker may claim synthetic endpoints. The release API stays
# live. The receiver certificate is trusted solely by the test sender.
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=hooks.relay-demo.com \
  -addext subjectAltName=DNS:hooks.relay-demo.com -keyout receiver.key -out receiver.crt 2>/dev/null
./staging.test -test.v -test.timeout=60s -test.run '^TestStage'
psql -Xq -h /tmp -v ON_ERROR_STOP=1 <<'SQL'
DO $$
BEGIN
  IF (SELECT count(*) FROM events) <> 1
    OR (SELECT count(*) FROM deliveries) <> 6
    OR (SELECT count(*) FROM deliveries WHERE state='succeeded') <> 2
    OR (SELECT count(*) FROM deliveries WHERE state='dead' AND last_error_code='destination_policy') <> 3
    OR (SELECT count(*) FROM deliveries WHERE state='dead' AND last_error_code='http_permanent') <> 1
    OR (SELECT count(*) FROM delivery_attempts) <> 7
    OR (SELECT count(*) FROM delivery_attempts WHERE outcome='permanent' AND error_code='destination_policy' AND http_status IS NULL) <> 3
    OR (SELECT count(*) FROM delivery_attempts WHERE outcome='permanent' AND http_status=302) <> 1
    OR (SELECT count(*) FROM delivery_attempts WHERE outcome='success' AND http_status=204) <> 2
    OR NOT EXISTS (
      SELECT FROM delivery_attempts a JOIN delivery_attempts b
        ON a.tenant_id=b.tenant_id AND a.delivery_id=b.delivery_id
      WHERE a.attempt_no=1 AND a.outcome='retryable' AND a.http_status=503
        AND b.attempt_no=2 AND b.outcome='success' AND b.http_status=204
        AND b.started_at >= a.finished_at + interval '1 second'
    ) THEN RAISE EXCEPTION 'HTTPS staging reconciliation failed';
  END IF;
END $$;
SQL
echo 'HTTPS staging reconciled 1 event, 6 deliveries, 7 attempts, 2 successes and 4 expected terminal rejections'
if [[ $1 == recovery ]]; then
  source /tmp/recovery.sh
  exit 0
fi
kill -TERM "$api"
wait "$api"
pg_ctl -D /tmp/pg -m fast -w stop
SH
echo 'Production TLS verified migration, hostname rejection, admin, API and dispatch readiness and graceful stop'
