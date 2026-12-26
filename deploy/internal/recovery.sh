# Sourced only by the managed internal wrapper under its exclusive lock.
# Neither the recovery key nor a plaintext database dump enters Docker build inputs.
snapshot=(compose.env ca.crt ca.key services.json current keys tls)
format=internal-v1
if [[ -d $state/journal ]]; then
  snapshot+=(journal)
  format=internal-v2
fi

check_snapshot() {
  local bad cert_public key_public
  [[ ! -e $state/applying && -f $state/current/routes && -d $state/keys && -d $state/tls ]] ||
    fail 'Incomplete internal installation'
  bad=$(cd "$state" && find "${snapshot[@]}" ! -type d ! -type f -print -quit)
  [[ -z $bad ]] || fail 'Unsafe private state'
  for item in services.json ca.crt; do
    cmp -s "$state/$item" "$state/current/$item" || fail 'Apply pending changes before backup'
  done
  openssl x509 -in "$state/ca.crt" -noout -checkend 0 >/dev/null
  cert_public=$(openssl x509 -in "$state/ca.crt" -pubkey -noout) || fail 'Invalid CA'
  key_public=$(openssl pkey -in "$state/ca.key" -pubout </dev/null 2>/dev/null) || fail 'Invalid CA key'
  [[ -n $cert_public && $cert_public == "$key_public" ]] || fail 'CA key mismatch'
}

full_backup() (
  : "${RELAY_BACKUP_DIR:?set a private external directory}" "${RELAY_BACKUP_CERT:?set a trusted recipient certificate}"
  dest=$(cd -- "$RELAY_BACKUP_DIR" && pwd -P)
  case "$dest/" in "$(pwd -P)/"*) fail 'Use a private directory outside the checkout' ;; esac
  openssl x509 -in "$RELAY_BACKUP_CERT" -noout -checkend 0 >/dev/null
  check_snapshot
  dc exec -T postgres pg_isready -q -U postgres -d relay
  dc stop api worker
  if [[ $format == internal-v2 ]]; then dc stop journal; fi
  echo 'API and dispatch paused. Use internal-start after backup if safe.' >&2
  dc run --rm --no-deps -T verify
  work=$(mktemp -d "$dest/.relay-internal.XXXXXXXX")
  trap 'rm -f -- "$work"/{relay-*.cms,relay-*.sha256,relay_backup.prom,db.cms,state.cms,version,bundle,receipt}; rmdir "$work"' EXIT
  export RELAY_BACKUP_DIR="$work"
  source deploy/local/backup.sh > "$work/receipt"
  read -r _ dbname < "$work/receipt"
  mv "$work/$dbname" "$work/db.cms"
  printf '%s %s\n' "$format" "$version" > "$work/version"
  tar -cf - -C "$state" "${snapshot[@]}" -C "$work" version |
    openssl cms -encrypt -binary -stream -outform DER \
      -aes-256-gcm -recip "$RELAY_BACKUP_CERT" -keyopt rsa_padding_mode:oaep > "$work/state.cms" ||
    fail 'State encryption failed'
  tar -cf "$work/bundle" -C "$work" state.cms db.cms
  digest=$(sha256sum < "$work/bundle")
  name="internal-$(date -u +%Y%m%dT%H%M%SZ)-${work##*.}.tar"
  printf '%s  %s\n' "${digest%% *}" "$name" > "$work/receipt"
  ln -T -- "$work/bundle" "$dest/$name"
  ln -T -- "$work/receipt" "$dest/$name.sha256"
  cat "$work/receipt"
)

decrypt_member() {
  openssl cms -decrypt -binary -inform DER -in "$state/lock/$1.cms" \
    -inkey "$RELAY_RECOVERY_KEY" </dev/null 2>/dev/null
}

prepare_restore() {
  : "${RELAY_RECOVERY_ARCHIVE:?set archive}" "${RELAY_RECOVERY_SHA256:?set independent trusted digest}" "${RELAY_RECOVERY_KEY:?set protected recovery key}"
  touch "$state/restoring"
  trap 'rm -f -- "$state/lock"/{input,state.cms,db.cms,public}; rmdir "$state/lock"' EXIT
  [[ -f $RELAY_RECOVERY_ARCHIVE && -f $RELAY_RECOVERY_KEY && $RELAY_RECOVERY_SHA256 =~ ^[0-9a-f]{64}$ ]] ||
    fail 'Invalid recovery inputs'
  cp -- "$RELAY_RECOVERY_ARCHIVE" "$state/lock/input"
  digest=$(sha256sum < "$state/lock/input")
  [[ ${digest%% *} == "$RELAY_RECOVERY_SHA256" ]] || fail 'Untrusted recovery archive'
  # Only the trusted backup writer can supply the digest. Authenticate each
  # private copy completely before allowing any plaintext into tar or Postgres.
  for part in state db; do
    tar -xOf "$state/lock/input" "$part.cms" > "$state/lock/$part.cms"
    decrypt_member "$part" >/dev/null || fail 'Recovery authentication failed'
  done
  saved_version=$(decrypt_member state | tar -xOf - version)
  case "$saved_version" in
    "internal-v1 $version") ;;
    "internal-v2 $version") snapshot+=(journal); format=internal-v2 ;;
    *) fail 'Use the original release for recovery' ;;
  esac
  decrypt_member state | tar --no-same-owner --no-same-permissions -xf - -C "$state" "${snapshot[@]}" version
  check_snapshot
  chmod 600 "$config"
  chmod 755 "$state/current"
  chmod 644 "$state/current"/{ca.crt,services.json,routes}
  mkdir "$state/candidate"
  # Never reuse the source Docker identity, even when its volume is offline.
  new_project=$prefix$(openssl rand -hex 10)
  sed "s/^COMPOSE_PROJECT_NAME=.*/COMPOSE_PROJECT_NAME=$new_project/" "$config" > "$state/initial"
  mv "$state/initial" "$config"
  [[ $(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config") == "$new_project" ]] || fail 'Invalid recovery identity'
}

finish_restore() {
  dc build migrate
  dc up -d --wait --wait-timeout 90 postgres
  # Only a fresh database on a new, fingerprint-bound volume is eligible.
  empty=$(dc exec -T postgres psql -XAtqw -U postgres -d relay -v ON_ERROR_STOP=1 \
    -c "SELECT NOT EXISTS (SELECT FROM pg_class WHERE relnamespace='public'::regnamespace)" | tr -d '\r')
  [[ $empty == t ]] || fail 'Recovery database is not empty'
  decrypt_member db | base64 | dc exec -T -u postgres postgres bash -euo pipefail -c '
    base64 -d | pg_restore --no-password --exit-on-error --single-transaction --dbname=relay >/dev/null 2>&1
  ' || fail 'Database restore failed'
  dc run --rm --no-deps -T verify
  # Provision the isolated receiver network without running the dispatcher.
  dc up --no-deps --no-start --no-build worker
  rm "$state/restoring"
  echo "Restored. Keep source fenced. Connect receivers to ${project}_receivers before internal-start."
}
