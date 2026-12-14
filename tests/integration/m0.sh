#!/bin/sh
set -eu
export MSYS_NO_PATHCONV=1
POSTGRES_PASSWORD=$(openssl rand -hex 32)
MIGRATION_PASSWORD=$(openssl rand -hex 32)
export POSTGRES_PASSWORD MIGRATION_PASSWORD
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
  WHERE version_id=1 AND is_applied AND current_setting('server_version_num')::int / 10000=18
    AND NOT (SELECT rolsuper FROM pg_roles WHERE rolname='relay_migrate')
    AND (SELECT tableowner FROM pg_tables WHERE schemaname='public' AND tablename='goose_db_version')='relay_migrate';")
test "$result" = 1
COMPOSE_PROJECT_NAME="$project" COMPOSE_ENV_FILES=.env.example "${1:-make}" smoke
dc stop api worker
for service in api worker; do
  test "$(docker inspect -f '{{.State.ExitCode}}:{{.Config.User}}' "$(dc ps -aq "$service")")" = '0:65532:65532'
done
