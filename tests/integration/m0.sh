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
production_config() {
  docker compose --env-file deploy/production.env.example -f compose.production.yaml "$@" config --services
}
services=$(production_config | tr -d '\r' | sort)
test "$services" = "$(printf 'api\nmigrate')"
services=$(production_config --profile dispatch --profile admin | tr -d '\r' | sort)
test "$services" = "$(printf 'admin\napi\nmigrate\nworker')"
if RELAY_EGRESS_DENY_CIDRS='' production_config --profile dispatch >/dev/null 2>&1; then
  echo 'Production accepted an empty egress policy' >&2
  exit 1
fi
fixture="${project}-fixture"
fixture_image="${project}-worker-fixture:m7"
cleanup_test() {
  docker container rm -f "$fixture" >/dev/null 2>&1 || true
  dc unpause postgres >/dev/null 2>&1 || true
  dc down --timeout 10
  for ref in "$fixture_image" "${project}-app:m6"; do
    if docker image inspect "$ref" >/dev/null 2>&1; then
      docker image rm --no-prune "$ref" >/dev/null
    fi
  done
}
trap cleanup_test EXIT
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
test "$(curl --noproxy '*' -sS --max-time 5 -o /dev/null -w '%{http_code}' "http://$port/metrics")" = 404
dc exec -T api /bin/relay-api readycheck
dc exec -T api /bin/relay-api metricscheck
if dc exec -T worker /bin/relay-worker readycheck >/dev/null 2>&1; then
  echo 'health-only worker unexpectedly ready for dispatch' >&2
  exit 1
fi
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

. tests/integration/release-lifecycle.sh

# Only synthetic rows enter the tmpfs-backed PostgreSQL instance.
dc exec -T postgres psql -Xq -v ON_ERROR_STOP=1 -U postgres -d relay -v tenant="$tenant" <<'SQL'
WITH seeded_endpoint AS (
    INSERT INTO endpoints (id, tenant_id, url, signing_key_version, master_key_id, encrypted_secret, nonce)
    VALUES (gen_random_uuid(), :'tenant', 'https://hooks.relay-demo.com/backup-fixture', 1, 'test-1',
            decode(repeat('14', 48), 'hex'), decode(repeat('27', 12), 'hex'))
    RETURNING id
), seeded_event AS (
    INSERT INTO events (tenant_id, idempotency_key, request_hash, event_type, body, initial_delivery_count)
    VALUES (:'tenant', 'backup-fixture', decode(repeat('19', 32), 'hex'), 'fixture.created', '{"fixture":true}', 1)
    RETURNING id
)
INSERT INTO deliveries (tenant_id, event_id, endpoint_id)
SELECT :'tenant', seeded_event.id, seeded_endpoint.id FROM seeded_event, seeded_endpoint;
SQL

dc stop worker
dc up -d --wait --wait-timeout 30 --no-deps worker
test "$(dc exec -T postgres psql -XAt -v ON_ERROR_STOP=1 -U postgres -d relay -c "
  SELECT count(*) FROM deliveries d JOIN events e ON e.tenant_id=d.tenant_id AND e.id=d.event_id
  WHERE e.idempotency_key='backup-fixture' AND d.state='pending';")" = 1

# Keep the archive inside the disposable container and restore to a separate database.
dc exec -T postgres sh -ceu '
  umask 077
  archive=$(mktemp)
  trap "rm -f -- \"\$archive\"" EXIT
  pg_dump -U postgres --format=custom --file="$archive" relay
  createdb -U postgres relay_restore
  pg_restore -U postgres --exit-on-error --single-transaction --dbname=relay_restore "$archive"
'
dc exec -T postgres psql -Xq -v ON_ERROR_STOP=1 -U postgres -d relay_restore <<'SQL'
DO $$
DECLARE
    restored_delivery uuid;
    foreign_tenant uuid;
    rejected_constraint text;
BEGIN
    SELECT d.id INTO STRICT restored_delivery
    FROM deliveries d
    JOIN events e ON e.tenant_id=d.tenant_id AND e.id=d.event_id
    JOIN endpoints p ON p.tenant_id=d.tenant_id AND p.id=d.endpoint_id
    WHERE e.idempotency_key='backup-fixture' AND e.body='{"fixture":true}'::bytea
      AND p.url='https://hooks.relay-demo.com/backup-fixture' AND d.state='pending';

    IF NOT EXISTS (SELECT FROM goose_db_version WHERE version_id=4 AND is_applied)
       OR NOT has_column_privilege('relay_api','events','id','SELECT')
       OR has_column_privilege('relay_api','events','body','SELECT') THEN
        RAISE EXCEPTION 'restore lost migration metadata or role permissions';
    END IF;

    INSERT INTO tenants (name) VALUES ('foreign restore fixture') RETURNING id INTO foreign_tenant;
    BEGIN
        INSERT INTO delivery_attempts (tenant_id, delivery_id, attempt_no, lease_token)
        VALUES (foreign_tenant, restored_delivery, 1, gen_random_uuid());
        RAISE EXCEPTION 'restore accepted a cross-tenant attempt';
    EXCEPTION WHEN foreign_key_violation THEN
        GET STACKED DIAGNOSTICS rejected_constraint = CONSTRAINT_NAME;
        IF rejected_constraint <> 'delivery_attempts_delivery_fk' THEN
            RAISE;
        END IF;
    END;
END $$;
SQL
echo 'Backup restore verified queued fixture, migration metadata, role grants and tenant isolation'

. tests/integration/m8-grants.sh
sh tests/integration/m8-tls.sh "$(dc ps -q api)" "$(docker inspect -f '{{.Image}}' "$(dc ps -q postgres)")" recovery
dc pause postgres
dc exec -T api /bin/relay-api healthcheck
if dc exec -T api /bin/relay-api readycheck >/dev/null 2>&1; then
  echo 'API unexpectedly ready while PostgreSQL was paused' >&2
  exit 1
fi
dc unpause postgres
tries=0
until dc exec -T api /bin/relay-api readycheck >/dev/null 2>&1; do
  tries=$((tries+1))
  if test "$tries" -ge 15; then
    echo 'API did not reconnect after PostgreSQL resumed' >&2
    exit 1
  fi
  sleep 1
done
echo 'API readiness recovered after PostgreSQL resumed'

# The temporary Postgres service is no longer needed after the rehearsal.
dc stop postgres
dc exec -T api /bin/relay-api healthcheck
if dc exec -T api /bin/relay-api readycheck >/dev/null 2>&1; then
  echo 'API unexpectedly ready with PostgreSQL stopped' >&2
  exit 1
fi

dc stop api worker
for service in api worker; do
  test "$(docker inspect -f '{{.State.ExitCode}}:{{.Config.User}}' "$(dc ps -aq "$service")")" = '0:65532:65532'
done
