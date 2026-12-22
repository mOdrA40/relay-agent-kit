#!/usr/bin/env bash
# Run with a protected libpq connection profile and a trusted recipient.
set -euo pipefail
umask 077
: "${PGDATABASE:?set a database name}" "${RELAY_BACKUP_DIR:?set a private backup directory}"
: "${RELAY_BACKUP_CERT:?set the recovery certificate}" "${RELAY_TEXTFILE_DIR:?set a private collector directory}"
[[ $PGDATABASE =~ ^[a-zA-Z_][a-zA-Z_0-9]*$ && $RELAY_BACKUP_DIR = /* && $RELAY_TEXTFILE_DIR = /* ]]
[[ -d $RELAY_BACKUP_DIR && -d $RELAY_TEXTFILE_DIR && -f $RELAY_BACKUP_CERT ]]
[[ -z ${PGSERVICE:-} && -z ${PGHOSTADDR:-} && -n ${PGHOST:-} && $PGHOST != *,* &&
   ( $PGHOST = /* || ( ${PGSSLMODE:-} = verify-full && -f ${PGSSLROOTCERT:-} ) ) ]] ||
  { echo 'Use a trusted local socket or verified TLS host' >&2; exit 1; }
openssl x509 -in "$RELAY_BACKUP_CERT" -noout -checkend 0 >/dev/null
exec 9>"$RELAY_BACKUP_DIR/.relay.lock"
flock -n 9 || { echo 'Backup already running' >&2; exit 1; }
partial=$(mktemp "$RELAY_BACKUP_DIR/.partial.XXXXXXXX")
metric=''
trap 'rm -f -- "$partial"; if [[ -n $metric ]]; then rm -f -- "$metric"; fi' EXIT
started=$(date +%s)
name="relay-$(date -u +%Y%m%dT%H%M%SZ)-${partial##*.}.cms"
# Fail the entire pipeline if either side fails. No plaintext dump file.
if ! pg_dump --no-password --format=custom --lock-wait-timeout=30s 2>/dev/null |
  openssl cms -encrypt -binary -stream -outform DER -out "$partial" \
    -aes-256-gcm -recip "$RELAY_BACKUP_CERT" -keyopt rsa_padding_mode:oaep 2>/dev/null; then
  echo 'Database backup failed' >&2
  exit 1
fi
test -s "$partial"
digest=$(sha256sum < "$partial")
ln -- "$partial" "$RELAY_BACKUP_DIR/$name"
sync -f "$RELAY_BACKUP_DIR"
# Send this receipt to an independent trusted inventory.
printf '%s  %s\n' "${digest%% *}" "$name"
metric=$(mktemp "$RELAY_TEXTFILE_DIR/.relay.XXXXXXXX")
printf 'relay_backup_last_success_timestamp_seconds %s\n' "$started" > "$metric"
chmod 0640 "$metric"
mv -T -- "$metric" "$RELAY_TEXTFILE_DIR/relay_backup.prom"
metric=''
