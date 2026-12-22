#!/usr/bin/env bash
# Sourced only in the network-disabled M8/M9 rehearsal, with /tmp on tmpfs.
set -euo pipefail
export RELAY_METRICS_ADDR=127.0.0.1:9090
./staging.test -test.v -test.timeout=45s -test.run '^TestRecoverySeed$'
export PGHOST=/tmp PGDATABASE=postgres
sql() { psql -XAtqw -v ON_ERROR_STOP=1 -c "$1"; }
from_id=$(sql 'SELECT system_identifier FROM pg_control_system()')
before=$(sql "SELECT count(*) FROM deliveries WHERE state='pending'")
test "$before" = 1
mkdir -m 0700 inventory metrics scratch
export RELAY_BACKUP_DIR=/tmp/inventory RELAY_TEXTFILE_DIR=/tmp/metrics RELAY_RECOVERY_TMP=/tmp/scratch
export RELAY_BACKUP_CERT=/tmp/recipient.crt RELAY_RECOVERY_KEY=/tmp/recipient.key
openssl req -x509 -newkey rsa:3072 -nodes -days 1 -subj /CN=recovery \
  -keyout "$RELAY_RECOVERY_KEY" -out "$RELAY_BACKUP_CERT" 2>/dev/null
start_backup=$(date +%s%3N)
bash backup.sh > receipt
read -r digest name < receipt
archive="$RELAY_BACKUP_DIR/$name"
metric="$RELAY_TEXTFILE_DIR/relay_backup.prom"
grep -Eq '^relay_backup_last_success_timestamp_seconds [0-9]+$' "$metric"
cp "$metric" last-good
if PGHOST=127.0.0.1 PGSSLMODE=disable bash backup.sh >/dev/null 2>&1; then exit 1; fi
if PGDATABASE=missing_database bash backup.sh >rejected.log 2>&1; then exit 1; fi
test "$(cat rejected.log)" = 'Database backup failed'
cmp "$metric" last-good
test "$(find inventory -name '*.cms' | wc -l)" = 1
# This committed sentinel must fall outside the restored snapshot.
sql "INSERT INTO tenants(name) VALUES ('after-backup')"
test "$(sql "SELECT count(*) FROM tenants WHERE name='after-backup'")" = 1
failure=$(date +%s%3N)
pg_ctl -D /tmp/pg -m fast -w stop
./relay-api healthcheck
if ./relay-api readycheck >/dev/null 2>&1; then exit 1; fi
kill -TERM "$api"
wait "$api"

# Empty independent data directory. No globals or role passwords in the dump.
initdb -D /tmp/recovered --auth-local=trust --auth-host=scram-sha-256 >/dev/null
pg_ctl -D /tmp/recovered -l /tmp/recovered.log -o "-k /tmp -c ssl=on -c ssl_cert_file=/tmp/server.crt -c ssl_key_file=/tmp/server.key" -w start
test "$(sql 'SELECT system_identifier FROM pg_control_system()')" != "$from_id"
createdb -T template0 relay_recovered
export PGDATABASE=relay_recovered
for role in relay_migrate relay_admin relay_api relay_worker; do
  password=$(openssl rand -hex 32)
  printf "CREATE ROLE %s LOGIN PASSWORD '%s';\n" "$role" "$password" | psql -Xqw -v ON_ERROR_STOP=1
  printf 'postgres://%s:%s@localhost/relay_recovered?sslmode=verify-full&sslrootcert=/tmp/server.crt\n' "$role" "$password" > "$role"
done
sql 'GRANT CREATE ON SCHEMA public TO relay_migrate'
reject_restore() {
  local reason=$1
  shift
  if bash restore.sh "$@" >rejected.log 2>&1; then exit 1; fi
  test "$(cat rejected.log)" = "$reason"
}
head -c 256 "$archive" > truncated.cms
PGDATABASE=postgres reject_restore 'Refusing system database' "$archive" "$digest" postgres
PGHOST=127.0.0.1 PGSSLMODE=disable reject_restore 'Use a trusted local socket or verified TLS host' "$archive" "$digest" "$PGDATABASE"
reject_restore 'Backup digest mismatch' truncated.cms "$digest" "$PGDATABASE"
RELAY_RECOVERY_KEY=/tmp/server.key reject_restore 'Backup decryption failed' "$archive" "$digest" "$PGDATABASE"
# A valid dump must reach pg_restore and fail without exposing its diagnostics.
PGOPTIONS='-c default_transaction_read_only=on' reject_restore 'Database restore failed' "$archive" "$digest" "$PGDATABASE"
test "$(sql "SELECT to_regclass('public.events') IS NULL")" = t
bash restore.sh "$archive" "$digest" "$PGDATABASE"
reject_restore 'Expected an empty recovery database' "$archive" "$digest" "$PGDATABASE"
test "$(sql "SELECT count(*) FROM tenants WHERE name='after-backup'")" = 0
test "$(sql "SELECT count(*) FROM deliveries WHERE state='pending'")" = 1
test "$(sql "SELECT count(*) FROM delivery_attempts")" = 7
test "$(sql "SELECT count(*) FROM events")" = 2
test "$(sql "SELECT has_column_privilege('relay_worker','events','body','SELECT') AND NOT has_column_privilege('relay_api','events','body','SELECT')")" = t
test "$(sql "SELECT bool_and(convalidated) FROM pg_constraint WHERE conrelid='deliveries'::regclass AND contype='f'")" = t
test "$(sql "SELECT count(*) FROM goose_db_version WHERE version_id=4 AND is_applied")" = 1
# libpq tools use the local recovery socket. Production processes must
# only receive their own TLS DSN files, without libpq environment overrides.
unset PGHOST PGDATABASE
DATABASE_URL_FILE=/tmp/relay_api ./relay-api &
api=$!
tries=0
until ./relay-api readycheck >/dev/null 2>&1; do
  tries=$((tries+1))
  test "$tries" -lt 15
  sleep 1
done
ready=$(date +%s%3N)
./staging.test -test.v -test.timeout=45s -test.run '^TestRecoveryVerify$'
export PGHOST=/tmp PGDATABASE=relay_recovered
test "$(sql "SELECT count(*) FROM events")" = 2
test "$(sql "SELECT count(*) FROM delivery_attempts")" = 8
test "$(sql "SELECT count(*) FROM deliveries WHERE state='succeeded'")" = 3
test "$(sql "SELECT count(*) FROM deliveries WHERE state='dead'")" = 4
test "$(sql "SELECT count(*) FROM deliveries")" = 7
test -z "$(find scratch -mindepth 1 -print -quit)"
finished=$(date +%s%3N)
kill -TERM "$api"
wait "$api"
pg_ctl -D /tmp/recovered -m fast -w stop
printf 'DR verified independent cluster, one excluded sentinel, backup age bound %d ms, API ready %d ms, signed recovery verified %d ms\n' \
  "$((failure-start_backup))" "$((ready-failure))" "$((finished-failure))"
