#!/bin/sh
set -eu
export MSYS_NO_PATHCONV=1
POSTGRES_PASSWORD=$(openssl rand -hex 32)
MIGRATION_PASSWORD=$(openssl rand -hex 32)
export POSTGRES_PASSWORD MIGRATION_PASSWORD
API_PASSWORD=$(openssl rand -hex 32)
ADMIN_PASSWORD=$(openssl rand -hex 32)
RELAY_MASTER_KEY_B64=$(openssl rand -base64 32)
export API_PASSWORD ADMIN_PASSWORD RELAY_MASTER_KEY_B64
export RELAY_MASTER_KEY_ID=test-1 RELAY_LOCAL_PORT=0
export RELAY_METRICS_ADDR=127.0.0.1:9090
suffix=$(openssl rand -hex 8)
project="relaytest${suffix:?}"
dc() {
  docker compose --env-file .env.example -p "$project" -f compose.yaml -f compose.test.yaml "$@"
}
dc config -q
trap 'dc down --timeout 10' EXIT
dc build migrate
dc up -d --wait --wait-timeout 90 api worker
dc run --rm --no-deps migrate
result=$(dc exec -T postgres psql -XAt -v ON_ERROR_STOP=1 -U postgres -d relay -c "
  SELECT count(*) FROM goose_db_version
  WHERE version_id=4 AND is_applied AND current_setting('server_version_num')::int / 10000=18
    AND NOT (SELECT rolsuper FROM pg_roles WHERE rolname='relay_migrate')
    AND (SELECT tableowner FROM pg_tables WHERE schemaname='public' AND tablename='goose_db_version')='relay_migrate';")
test "$result" = 1
port=$(dc port api 8080 | tr -d '\r')
case "$port" in 127.0.0.1:*) ;; *) echo 'API loopback port unavailable' >&2; exit 1 ;; esac
test "$(curl --noproxy '*' -sS --max-time 5 -o /dev/null -w '%{http_code}' "http://$port/v1/endpoints")" = 401
test "$(curl --noproxy '*' -sS --max-time 5 -X POST -o /dev/null -w '%{http_code}' "http://$port/v1/events")" = 401
tenant=$(dc run --rm --no-deps -T admin tenant create integration | tr -d '\r')
test "${#tenant}" = 36
# A pipe must never receive a credential, even for a real tenant.
if dc run --rm --no-deps -T admin key create "$tenant" >/dev/null 2>&1; then
  echo 'API key command unexpectedly accepted non-terminal output' >&2
  exit 1
fi
test "$(dc exec -T postgres psql -XAt -U postgres -d relay -c 'SELECT count(*) FROM api_keys')" = 0
COMPOSE_PROJECT_NAME="$project" COMPOSE_ENV_FILES=.env.example "${1:-make}" smoke
test "$(dc exec -T postgres psql -XAt -U postgres -d relay -c "SELECT rolcanlogin FROM pg_roles WHERE rolname='relay_worker'")" = f
if dc exec -T worker /bin/relay-worker simulate >/dev/null 2>&1; then
  echo 'standard worker image unexpectedly enabled simulation' >&2
  exit 1
fi
dc stop api worker
for service in api worker; do
  test "$(docker inspect -f '{{.State.ExitCode}}:{{.Config.User}}' "$(dc ps -aq "$service")")" = '0:65532:65532'
done
