#!/bin/sh
# Sourced from m0.sh against its disposable cluster. Keep the same relative
# paths as the operator checkout so psql exercises the real include.
grant_dir=$(dc exec -T postgres mktemp -d | tr -d '\r')
test -n "$grant_dir"
dc exec -T postgres mkdir -p "$grant_dir/deploy" "$grant_dir/cmd/relay-admin"
dc exec -T postgres sh -ec 'cat > "$1/deploy/production-grants.sql"' sh "$grant_dir" <deploy/production-grants.sql
dc exec -T postgres sh -ec 'cat > "$1/cmd/relay-admin/grants.sql"' sh "$grant_dir" <cmd/relay-admin/grants.sql

grant_psql() {
  dc exec -T postgres psql -Xq -v ON_ERROR_STOP=1 -U postgres -d relay -v script="$grant_dir/deploy/production-grants.sql"
}

grant_psql <<'SQL'
BEGIN;
ALTER ROLE relay_worker LOGIN;
SET LOCAL ROLE relay_migrate;
REVOKE SELECT (body) ON events FROM relay_worker;
REVOKE UPDATE (enabled) ON endpoints FROM relay_api;
REVOKE DELETE ON delivery_attempts FROM relay_admin;
\i :script
\i :script
SET LOCAL ROLE relay_api;
UPDATE endpoints SET enabled = false WHERE false;
SET LOCAL ROLE relay_worker;
SELECT body FROM events WHERE false;
SET LOCAL ROLE relay_admin;
DELETE FROM delivery_attempts WHERE false;
ROLLBACK;
SQL

# Only the expected guard failure qualifies. Closing psql rolls back the
# transaction, including the simulated accidental PUBLIC access.
if grant_result=$(grant_psql 2>&1 <<'SQL'
BEGIN;
ALTER ROLE relay_worker LOGIN;
SET LOCAL ROLE relay_migrate;
GRANT SELECT (body) ON events TO PUBLIC;
\i :script
ROLLBACK;
SQL
); then
  echo 'Production grants accepted unexpected event access' >&2
  exit 1
fi
case "$grant_result" in
  *'excess privileges on protected Relay columns'*) ;;
  *) echo 'Unexpected production grants test failure' >&2; exit 1 ;;
esac
test "$(dc exec -T postgres psql -XAt -U postgres -d relay -c "SELECT has_column_privilege('relay_api','events','body','SELECT')")" = f
echo 'Production grants verified role separation, reapplication and rejection of excess access'
