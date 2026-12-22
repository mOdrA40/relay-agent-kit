#!/usr/bin/env bash
# Sourced by the local Compose wrapper. Keep its traps and environment intact.
(
  set -euo pipefail
  umask 077
  : "${RELAY_BACKUP_DIR:?set a private archive directory outside the checkout}"
  : "${RELAY_BACKUP_CERT:?set the trusted public recovery certificate}"
  [[ -d $RELAY_BACKUP_DIR && -f $RELAY_BACKUP_CERT ]] ||
    { echo 'Missing backup directory or public certificate' >&2; exit 1; }
  dest=$(cd -- "$RELAY_BACKUP_DIR" && pwd -P)
  lock="$dest/.relay-backup.lock"
  mkdir -- "$lock" 2>/dev/null ||
    { echo 'Backup directory unavailable or backup already running' >&2; exit 1; }
  trap 'rm -f -- "$lock/archive" "$lock/receipt" "$lock/metric"; rmdir -- "$lock"' EXIT

  # Re-encode only the certificate. Never forward the original file, which
  # could contain other PEM blocks. Use text framing across Git Bash and Docker.
  {
    openssl x509 -in "$RELAY_BACKUP_CERT" -outform PEM | base64 -w 0 || exit 1
    printf '\n'
    cat deploy/recovery/backup.sh
  } | dc exec -T -u postgres postgres bash -euo pipefail -c '
    umask 077
    work=$(mktemp -d /tmp/relay-backup.XXXXXXXX)
    cleanup() {
      rm -f -- "$work"/{recipient.crt,backup.sh,receipt,.relay.lock,relay_backup.prom,relay-*.cms}
      rmdir -- "$work"
    }
    trap cleanup EXIT
    IFS= read -r cert
    printf "%s" "$cert" | base64 -d > "$work/recipient.crt"
    cat > "$work/backup.sh"
    export PGHOST=/var/run/postgresql PGUSER=postgres PGDATABASE=relay
    export RELAY_BACKUP_DIR="$work" RELAY_TEXTFILE_DIR="$work" RELAY_BACKUP_CERT="$work/recipient.crt"
    bash "$work/backup.sh" > "$work/receipt"
    read -r digest name < "$work/receipt"
    cat "$work/receipt" "$work/relay_backup.prom"
    base64 "$work/$name"
  ' | {
    IFS= read -r receipt || exit 1
    IFS= read -r metric || exit 1
    printf '%s\n' "$receipt" > "$lock/receipt" || exit 1
    printf '%s\n' "$metric" > "$lock/metric" || exit 1
    base64 -d > "$lock/archive"
  } || { echo 'Encrypted backup transfer failed' >&2; exit 1; }

  # A failed or interrupted transfer must never advance the local metric.
  read -r digest name < "$lock/receipt"
  [[ $name =~ ^relay-[0-9]{8}T[0-9]{6}Z-[a-zA-Z0-9]{8}\.cms$ &&
     $digest =~ ^[0-9a-f]{64}$ && -s "$lock/archive" ]] || exit 1
  grep -Eq '^relay_backup_last_success_timestamp_seconds [0-9]+$' "$lock/metric" || exit 1
  actual=$(sha256sum < "$lock/archive")
  [[ ${actual%% *} == "$digest" ]] || { echo 'Archive transfer failed' >&2; exit 1; }
  ln -T -- "$lock/archive" "$dest/$name" || exit 1
  ln -T -- "$lock/receipt" "$dest/$name.sha256" || exit 1
  printf '%s  %s\n' "$digest" "$name" || exit 1
  mv -T -- "$lock/metric" "$dest/relay_backup.prom"
)
