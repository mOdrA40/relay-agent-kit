#!/usr/bin/env bash
set +x
set -euo pipefail
umask 077
export MSYS_NO_PATHCONV=1 RELAY_SETUP_PORT=0 RELAY_SETUP_OCTET=81
unset COMPOSE_PROJECT_NAME COMPOSE_PROFILES API_PASSWORD ADMIN_PASSWORD POSTGRES_PASSWORD MIGRATION_PASSWORD
unset RELAY_LOCAL_PORT RELAY_MASTER_KEY_B64 RELAY_MASTER_KEY_ID RELAY_SERVICE_SUBNET INTERNAL_WORKER_PASSWORD
unset COMPOSE_FILE COMPOSE_ENV_FILES
case ${1:-} in
  capacity) export RELAY_SETUP_OCTET=85 ;;
  '') ;;
  *) exit 2 ;;
esac
tmp=$(mktemp -d)
trap 'rm -rf -- "${tmp:?}"' EXIT
mkdir "$tmp/src"
cp -R Dockerfile .dockerignore compose.yaml go.mod go.sum cmd internal db deploy examples "$tmp/src/"
# PostgreSQL reads these tracked bind mounts as a different UID.
chmod 0644 "$tmp/src/deploy"/{init,roles}.sql "$tmp/src/deploy"/internal/worker.sql
cp -R tests/integration/receiverprobe "$tmp/src/"
if [[ ${1:-} == capacity ]]; then
  cp bench/laptop.sh "$tmp/src/"
  cp -R tools/laptopload "$tmp/src/"
fi
cd "$tmp/src"
state=.relay-internal
config=$state/compose.env
RELAY_MANAGED_VERSION=$(cat internal/version/VERSION)
RELAY_OWNER_UID=$(id -u)
RELAY_OWNER_GID=$(id -g)
export RELAY_MANAGED_VERSION RELAY_OWNER_UID RELAY_OWNER_GID
dc() { docker compose --env-file "$config" -p "$project" -f compose.yaml -f deploy/local/compose.yaml -f deploy/internal/compose.yaml "$@"; }
cleanup() {
  if [[ -f $config ]]; then
    project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
    if [[ $project =~ ^relayinternal[0-9a-f]{20}$ ]]; then
      for name in orders billing; do
        docker rm -fv "$project-$name" "$project-$name-db" >/dev/null 2>&1 || true
        docker volume rm "$project-$name-data" >/dev/null 2>&1 || true
        docker network rm "$project-$name-private" >/dev/null 2>&1 || true
      done
      dc down --remove-orphans >/dev/null 2>&1 || true
      docker volume rm "${project}_pgdata" >/dev/null 2>&1 || true
      docker image rm "$project-app:$RELAY_MANAGED_VERSION" "$project-receiver" >/dev/null 2>&1 || true
    fi
  fi
  cd /
  rm -rf -- "${tmp:?}"
}
trap cleanup EXIT
trap 'echo "internal test failed at line $LINENO" >&2' ERR
if [[ ${1:-} == capacity ]]; then
  go build -o load.exe ./laptopload
  test -x ./load.exe
fi
ops() { bash deploy/local/relay.sh "internal-$1"; }
sql() { dc exec -T postgres psql -XAtqw -U postgres -d relay -v ON_ERROR_STOP=1 -c "$1" | tr -d '\r'; }
receiver_sql() {
  docker exec "$project-orders-db" psql -XAtqw -U postgres -d postgres -v ON_ERROR_STOP=1 -c "$1" | tr -d '\r'
}
probe() {
  docker run --rm --pull never --read-only --cap-drop ALL --security-opt no-new-privileges \
    --network "${project}_receivers" --user "$(id -u):$(id -g)" \
    -v "$base/probe:/probe:ro" -v "$base/$state/ca.crt:/ca.crt:ro" \
    -v "$base/$state/keys/$tenant/$endpoint:/run/receiver:ro" \
    --entrypoint /probe "$project-receiver" "$1"
}
expect() {
  for _ in {1..45}; do
    got=$(sql "$1")
    if [[ $got == "$2" ]]; then return; fi
    sleep 0.5
  done
  sql 'SELECT state,attempt_count,k.outcome,k.error_code,k.http_status FROM deliveries d LEFT JOIN delivery_attempts k ON k.delivery_id=d.id LIMIT 6'
  echo "expected $2, got $got" >&2; exit 1
}
apply() {
  ops apply
  RELAY_INTERNAL_PORT=$(dc port api 8080 | tr -d '\r' | cut -d: -f2)
  export RELAY_INTERNAL_PORT
}
status() {
  curl --noproxy '*' -sS --max-time 6 -H "@$state/header" -H 'Content-Type: application/json' -o "$state/response" -w '%{http_code}' "http://127.0.0.1:$RELAY_INTERNAL_PORT/v1/$1" "${@:2}" || printf failed
}
auth() {
  printf 'rlk_%s' "$(openssl rand -base64 32 | tr '+/' '-_' | tr -d '=')" > "$state/token"
  digest=$(sha256sum < "$state/token")
  sql "INSERT INTO api_keys(tenant_id,token_digest) VALUES ('$1',decode('${digest%% *}','hex'))"
  printf 'Authorization: Bearer %s\n' "$(cat "$state/token")" > "$state/header"
}
images() { docker inspect --format '{{.Image}}' "$(dc ps -q api | tr -d '\r')" "$(dc ps -q worker | tr -d '\r')"; }
ops setup
project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
[[ $project =~ ^relayinternal[0-9a-f]{20}$ ]]
if [[ ${1:-} != capacity ]]; then
  go build -o payment.exe ./examples/internal/payment
  CGO_ENABLED=0 GOOS=linux go build -o probe ./receiverprobe
fi
base=$(pwd -W 2>/dev/null || pwd)
docker build -q -f examples/internal/receiver/Dockerfile -t "$project-receiver" .
tenant=$(printf 'Payment\n' | ops tenant | tr -d '\r')
other=$(printf 'Other\n' | ops tenant | tr -d '\r')
[[ $tenant =~ ^[a-f0-9-]{36}$ && $other =~ ^[a-f0-9-]{36}$ ]]
export RELAY_EXAMPLE_TOKEN_FILE=$state/token
auth "$tenant"
printf 'orders\n' | ops cert
orders='{"tenant_id":"'"$tenant"'","url":"https://orders.relay.internal/hooks","ip":"172.30.'"$RELAY_SETUP_OCTET"'.10","event_types":["payment.success","payment.failed","payment.slow","payment.batch"]}'
billing='{"tenant_id":"'"$tenant"'","url":"https://billing.relay.internal/hooks","ip":"172.30.'"$RELAY_SETUP_OCTET"'.11","event_types":["payment.batch"]}'
if [[ ${1:-} == capacity ]]; then
  source ./laptop.sh
  exit 0
fi
printf '[%s]\n' "$orders" > "$state/services.json"
apply
before=$(images)
endpoint=$(awk '{print $3}' "$state/current/routes" | tr -d '\r')
bash examples/internal/receiver.sh orders "$tenant" 172.30.81.10
test "$(status endpoints -X POST -d '{}')" = 405
test "$(status "endpoints/$endpoint" -X DELETE)" = 405
result=$(./payment.exe payment.success order1)
[[ $result == *" 1" ]]
test "$(./payment.exe payment.success order1)" = "$result"
expect "SELECT state||attempt_count FROM deliveries WHERE event_id='${result% *}'" succeeded2
echo '503 retry, signature and idempotency OK'
result=$(./payment.exe payment.failed order2)
expect "SELECT state FROM deliveries WHERE event_id='${result% *}'" dead
id=$(sql "SELECT id FROM deliveries WHERE event_id='${result% *}'")
test "$(status "deliveries/$id/replay" -H 'Idempotency-Key: replay' -d '{}')" = 202
expect "SELECT state FROM deliveries WHERE event_id='${result% *}' AND generation=1" dead
echo 'dead and replay OK'
result=$(./payment.exe payment.slow order3)
for _ in {1..25}; do
  if docker logs "$project-orders" 2>&1 | grep -q '"msg":"applied","type":"payment.slow"'; then break; fi
  sleep 0.1
done
dc kill -s SIGKILL worker
expect "SELECT state FROM deliveries WHERE event_id='${result% *}'" in_flight
test "$(docker logs "$project-orders" 2>&1 | grep -c '"msg":"applied","type":"payment.slow"')" = 1
test "$(receiver_sql "SELECT count(*) FROM effects WHERE event_id='${result% *}'")" = 1
docker stop "$project-orders" >/dev/null
bash examples/internal/receiver.sh orders "$tenant" 172.30.81.10
sql "UPDATE deliveries SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE state='in_flight'"
dc up -d --no-deps --wait --wait-timeout 90 worker
expect "SELECT state||attempt_count FROM deliveries WHERE event_id='${result% *}'" succeeded2
expect "SELECT count(*) FROM delivery_attempts WHERE outcome='ambiguous'" 1
test "$(docker logs "$project-orders" 2>&1 | grep -c '"msg":"duplicate","type":"payment.slow"')" = 1
test "$(receiver_sql "SELECT count(*) FROM effects WHERE event_id='${result% *}'")" = 1
echo 'SIGKILL, ambiguous lease recovery and persisted deduplication after receiver restart OK'
printf '[%s]\n' "${orders/172.30.81.10/169.254.169.254}" > "$state/services.json"
if ops apply > ../rejection 2>&1; then exit 1; fi
test "$(status "endpoints/$endpoint")" = 200
printf 'billing\n' | ops cert
printf '[%s,%s]\n' "$orders" "$billing" > "$state/services.json"
apply
test "$(images)" = "$before"
grep -q "$endpoint" "$state/current/routes"
bash examples/internal/receiver.sh billing "$tenant" 172.30.81.11
./payment.exe payment.batch fanout 50
expect "SELECT count(*) FROM deliveries WHERE state='succeeded'" 102
expect "SELECT count(*) FROM deliveries WHERE state IN ('pending','retry_wait','in_flight')" 0
for name in orders billing; do
  test "$(docker logs "$project-$name" 2>&1 | grep -c '"msg":"applied","type":"other"')" = 50
done
echo '100 signed deliveries, zero backlog, unchanged API and worker images'
# Force a database failure after the inbox insert, then redeliver the same ID.
counts="SELECT (SELECT count(*) FROM inbox), (SELECT count(*) FROM effects)"
test "$(receiver_sql "$counts")" = '52|52'
probe tamper
test "$(receiver_sql "$counts")" = '52|52'
receiver_sql 'ALTER TABLE effects ADD CONSTRAINT fail_effect CHECK (false) NOT VALID'
probe unavailable
test "$(receiver_sql "$counts")" = '52|52'
receiver_sql 'ALTER TABLE effects DROP CONSTRAINT fail_effect'
docker stop "$project-orders-db" >/dev/null
probe unavailable
outage=$(./payment.exe payment.success outage)
expect "SELECT EXISTS (SELECT 1 FROM delivery_attempts a JOIN deliveries d ON d.tenant_id=a.tenant_id AND d.id=a.delivery_id WHERE d.event_id='${outage% *}' AND a.http_status=503)" t
docker start "$project-orders-db" >/dev/null
expect "SELECT state FROM deliveries WHERE event_id='${outage% *}'" succeeded
test "$(receiver_sql "SELECT count(*) FROM effects WHERE event_id='${outage% *}'")" = 1
test "$(receiver_sql "$counts")" = '53|53'
probe concurrent
test "$(receiver_sql "$counts")" = '54|54'
echo 'tamper denial, transaction rollback, DB outage and 10 concurrent signed retries OK'
auth "$other"
test "$(status "endpoints/$endpoint")" = 404
[[ $(./payment.exe payment.batch isolated) == *" 0" ]]
# A well-formed route for a nonexistent tenant fails after the pause.
# Starting with an incomplete snapshot must be impossible.
printf '[%s]\n' "${orders/$tenant/00000000-0000-4000-8000-000000000001}" > "$state/services.json"
if ops apply > ../unknown-tenant 2>&1; then exit 1; fi
test -f "$state/applying"
if ops start > ../incomplete 2>&1; then exit 1; fi
expect 'SELECT count(*) FROM endpoints WHERE enabled' 2
echo '[]' > "$state/services.json"
apply
test ! -e "$state/applying"
expect 'SELECT count(*) FROM endpoints WHERE enabled' 0
echo 'tenant isolation, failed apply recovery and removal OK'
