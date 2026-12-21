#!/bin/sh
# Run release binaries with a second disposable PostgreSQL on isolated loopback.
set -eu
export MSYS_NO_PATHCONV=1
api=$1
pg_image=$2
stage_image=$(docker build -q --target staging-tests .)
stage=$(docker create --network none "$stage_image")
trap 'docker container rm "$stage" >/dev/null' EXIT
tls=$(docker run --rm -d --network none --user postgres --tmpfs /tmp:rw,exec,mode=1777 --entrypoint sleep "$pg_image" 180)
trap 'docker stop -t 1 "$tls" >/dev/null 2>&1 || true; docker container rm "$stage" >/dev/null' EXIT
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
docker exec -i "$tls" sh -eu <<'SH'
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
psql -Xq -h /tmp -v ON_ERROR_STOP=1 -c 'ALTER ROLE relay_api SET synchronous_commit=off'
expect_rejection
psql -Xq -h /tmp -v ON_ERROR_STOP=1 -c 'ALTER ROLE relay_api RESET synchronous_commit; GRANT CREATE ON SCHEMA public TO relay_api'
expect_rejection
psql -Xq -h /tmp -v ON_ERROR_STOP=1 -c 'REVOKE CREATE ON SCHEMA public FROM relay_api'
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
kill -TERM "$api"
wait "$api"
pg_ctl -D /tmp/pg -m fast -w stop
SH
echo 'Production TLS verified migration, hostname rejection, admin, API and dispatch readiness and graceful stop'
