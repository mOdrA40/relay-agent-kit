#!/usr/bin/env bash
# Usage: restore.sh ARCHIVE TRUSTED_SHA256 EMPTY_DATABASE
set -euo pipefail
umask 077
: "${RELAY_RECOVERY_KEY:?set the protected recovery key path}" "${PGDATABASE:?set target database}"
: "${RELAY_RECOVERY_TMP:?set a private encrypted scratch directory or tmpfs}"
[[ $# = 3 && -f $1 && $2 =~ ^[0-9a-f]{64}$ && $3 =~ ^[a-zA-Z_][a-zA-Z_0-9]*$ && $PGDATABASE = "$3" ]]
[[ $RELAY_RECOVERY_TMP = /* && -d $RELAY_RECOVERY_TMP ]]
case "$3" in postgres|template0|template1) echo 'Refusing system database' >&2; exit 1 ;; esac
[[ -z ${PGSERVICE:-} && -z ${PGHOSTADDR:-} && -n ${PGHOST:-} && $PGHOST != *,* &&
   ( $PGHOST = /* || ( ${PGSSLMODE:-} = verify-full && -f ${PGSSLROOTCERT:-} ) ) ]] ||
  { echo 'Use a trusted local socket or verified TLS host' >&2; exit 1; }
work=$(mktemp -d "$RELAY_RECOVERY_TMP/restore.XXXXXXXX")
trap 'rm -f -- "$work/input.cms" "$work/archive"; rmdir -- "$work"' EXIT
# Verify the exact bytes we will decrypt. Never pipe unauthenticated
# intermediate plaintext to pg_restore, even with --single-transaction.
cp -- "$1" "$work/input.cms"
digest=$(sha256sum < "$work/input.cms")
[[ ${digest%% *} = "$2" ]] || { echo 'Backup digest mismatch' >&2; exit 1; }
if ! openssl cms -decrypt -binary -inform DER -in "$work/input.cms" \
  -inkey "$RELAY_RECOVERY_KEY" -out "$work/archive" </dev/null 2>/dev/null; then
  echo 'Backup decryption failed' >&2
  exit 1
fi
pg_restore --list "$work/archive" >/dev/null 2>&1 ||
  { echo 'Backup archive unreadable' >&2; exit 1; }
target=$(psql -XAtqw -v ON_ERROR_STOP=1 <<'SQL'
SELECT current_database() WHERE NOT EXISTS (
  SELECT FROM pg_namespace WHERE nspname !~ '^pg_' AND nspname NOT IN ('public','information_schema')
) AND NOT EXISTS (
  SELECT FROM pg_class WHERE relnamespace = 'public'::regnamespace
) AND NOT EXISTS (
  SELECT FROM pg_proc WHERE pronamespace = 'public'::regnamespace
) AND NOT EXISTS (
  SELECT FROM pg_type WHERE typnamespace = 'public'::regnamespace
);
SQL
)
[[ $target = "$3" ]] || { echo 'Expected an empty recovery database' >&2; exit 1; }
# COPY errors may include row contents. Do not relay raw diagnostics to job logs.
pg_restore --no-password --exit-on-error --single-transaction --dbname="$3" "$work/archive" >/dev/null 2>&1 ||
  { echo 'Database restore failed' >&2; exit 1; }
