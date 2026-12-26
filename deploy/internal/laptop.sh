# All commands run under the existing installation lock. Native Docker auto-start
# would bypass the pause, incomplete-restore and volume identity checks.
pause_laptop() {
  if [[ -f $state/laptop-enabled ]]; then touch "$state/paused"; fi
}

laptop_status() {
  local last age
  if [[ ! -f $state/laptop-enabled ]]; then echo 'Automation disabled'
  elif [[ -e $state/paused ]]; then echo 'Automation paused'; return 0
  else echo 'Automation enabled'; fi
  doctor
  dc exec -T postgres psql -XAtqw -U postgres -d relay -v ON_ERROR_STOP=1 \
    -c "SELECT 'DB bytes='||pg_database_size(current_database())||' fsync='||current_setting('fsync')||' sync_commit='||current_setting('synchronous_commit')"
  dc exec -T postgres df -Pk /var/lib/postgresql
  dc ps --format '{{.Service}} {{.State}} {{.Health}}'
  if [[ -f $state/laptop-enabled ]]; then
    if [[ ! -f $state/last-backup ]]; then
      age=$(( $(date +%s) - $(stat -c %Y "$state/laptop-enabled") ))
      (( age >= 0 && age <= 129600 )) || fail 'First backup overdue'
      echo 'First scheduled backup pending. No verified archive yet.'
      return
    fi
    read -r last digest name < "$state/last-backup"
    [[ $last =~ ^[0-9]+$ && $digest =~ ^[0-9a-f]{64}$ && $name =~ ^internal-[a-zA-Z0-9-]+\.tar$ ]] ||
      fail 'Invalid backup receipt'
    age=$(( $(date +%s) - last ))
    echo "Last scheduled backup age: $age seconds"
    (( age >= 0 && age <= 129600 )) || fail 'Scheduled backup overdue'
    if [[ -n ${RELAY_BACKUP_DIR:-} ]]; then
      actual=$(sha256sum < "$RELAY_BACKUP_DIR/$name")
      [[ ${actual%% *} == "$digest" ]] || fail 'Scheduled archive changed'
    fi
  fi
}

laptop_action() {
  case "$action" in
    disable) rm -f "$state/laptop-enabled"; return ;;
    status) laptop_status; return ;;
    enable) dc build migrate ;;
    *) if [[ ! -f $state/laptop-enabled || -e $state/paused ]]; then echo 'Automation inactive'; return; fi ;;
  esac
  [[ ! -e $state/applying && -f $state/current/routes ]] || fail 'Incomplete registry apply'
  source deploy/internal/recovery.sh
  check_snapshot
  if [[ $action == scheduled-backup ]]; then
    # Pause until both the verified archive and application restart succeed.
    # A failed backup must never let an unattended task bypass a key mismatch.
    dc exec -T postgres pg_isready -q -U postgres -d relay
    openssl x509 -in "${RELAY_BACKUP_CERT:?missing recipient}" -noout -checkend 0 >/dev/null
    [[ -d ${RELAY_BACKUP_DIR:-} ]] || fail 'Missing archive directory'
    pause_laptop
    full_backup > "$state/backup-receipt"
    read -r digest name < "$state/backup-receipt"
    [[ $digest =~ ^[0-9a-f]{64}$ && $name =~ ^internal-[a-zA-Z0-9-]+\.tar$ ]] || fail 'Invalid archive receipt'
    actual=$(sha256sum < "$RELAY_BACKUP_DIR/$name")
    [[ ${actual%% *} == "$digest" ]] || fail 'Backup verification failed'
    printf '%s %s %s\n' "$(date +%s)" "$digest" "$name" > "$state/backup-receipt"
    mv -f "$state/backup-receipt" "$state/last-backup"
    rm -f "$state/backup-due"
  fi
  local options=(--no-build --pull never -d --wait --wait-timeout 90)
  if [[ $action != enable ]]; then options+=(--no-recreate); fi
  dc up "${options[@]}" postgres
  dc run --rm --no-deps -T verify
  dc up "${options[@]}" --no-deps api worker
  journal_up
  doctor
  if [[ $action == enable ]]; then touch "$state/laptop-enabled"; fi
  rm -f "$state/paused"
  if [[ $action == reconcile && -f $state/journal-enabled && ! -e $state/backup-due ]]; then journal_sync; fi
}
