#!/usr/bin/env bash
# Managed local stack only. Never source credentials as shell code.
set +x
set -euo pipefail
umask 077
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")/../.."
fail() { printf '%s\n' "$*" >&2; exit 1; }
action=${1:-}
state=.relay-local
prefix=relaylocal
default_port=8080
extra=()
if [[ $action == internal-* ]]; then
  state=.relay-internal
  prefix=relayinternal
  default_port=8181
  extra=(-f deploy/internal/compose.yaml)
  action=${action#internal-}
  unset INTERNAL_WORKER_PASSWORD RELAY_SERVICE_SUBNET
  RELAY_OWNER_UID=$(id -u)
  RELAY_OWNER_GID=$(id -g)
  export RELAY_OWNER_UID RELAY_OWNER_GID
  source deploy/internal/functions.sh
  source deploy/internal/journal.sh
fi
case "$action" in
  setup|start|stop|restart|doctor|tenant|key|revoke|backup) ;;
  apply|cert|list|backup-full|restore|enable|disable|reconcile|scheduled-backup|status|journal-init|journal-sync) [[ $state == .relay-internal ]] || fail 'Internal command only' ;;
  *) fail 'Expected setup, start, stop, restart, doctor, tenant, key, revoke or backup' ;;
esac
[[ $# == 1 ]] || fail 'Unexpected arguments'
for tool in docker openssl sha256sum; do
  command -v "$tool" >/dev/null || fail "Missing $tool"
done
docker compose version >/dev/null || fail 'Docker Compose is required'
[[ $(docker info --format '{{.OSType}}' | tr -d '\r') == linux ]] || fail 'Start Docker with Linux containers'

# Shell variables otherwise take precedence over the selected env file.
unset POSTGRES_PASSWORD MIGRATION_PASSWORD API_PASSWORD ADMIN_PASSWORD RELAY_MASTER_KEY_B64 RELAY_MASTER_KEY_ID
unset RELAY_LOCAL_PORT RELAY_METRICS_ADDR RELAY_DB_TIMEOUT RELAY_DB_MAX_CONNS RELAY_LOG_LEVEL
unset COMPOSE_PROJECT_NAME COMPOSE_PROFILES COMPOSE_ENV_FILES COMPOSE_FILE
config=$state/compose.env
version=$(cat internal/version/VERSION)
export RELAY_MANAGED_VERSION="$version"
fresh=no
if [[ $action == restore ]]; then
  [[ ! -e $state && ! -L $state ]] || fail 'Restore requires a new checkout without internal state'
  mkdir "$state"
  fresh=yes
elif [[ ! -e $state && ! -L $state ]]; then
  [[ $action == setup ]] || fail 'No managed installation. Run make setup first.'
  port=${RELAY_SETUP_PORT:-$default_port}
  if [[ $state == .relay-internal ]]; then
    octet=${RELAY_SETUP_OCTET:-80}
    [[ $octet =~ ^(0|[1-9][0-9]{0,2})$ && $octet -le 255 ]] || fail 'Invalid Docker subnet'
  fi
  [[ $port =~ ^(0|[1-9][0-9]{0,4})$ && $port -le 65535 ]] || fail 'Invalid RELAY_SETUP_PORT'
  mkdir "$state"
  fresh=yes
fi
[[ -d $state && ! -L $state ]] || fail 'Unsafe installation directory'
mkdir "$state/lock" 2>/dev/null || fail 'Installation locked. Check for a running operation.'
trap 'rmdir "$state/lock"' EXIT

case $(uname -s) in
  MINGW*|MSYS*)
    powershell.exe -NoProfile -NonInteractive -File deploy/local/privacy.ps1 "$fresh" "$state" ||
      fail 'Managed installation requires a private Windows directory'
    ;;
  *) [[ $(stat -c %a "$state") == 700 ]] || fail 'Require private installation directory 0700' ;;
esac

if [[ $action == restore ]]; then
  source deploy/internal/recovery.sh
  prepare_restore
elif [[ $fresh == yes ]]; then
  project=$prefix$(openssl rand -hex 10)
  {
    printf 'COMPOSE_PROJECT_NAME=%s\nRELAY_LOCAL_PORT=%s\n' "$project" "$port"
    for name in POSTGRES_PASSWORD MIGRATION_PASSWORD API_PASSWORD ADMIN_PASSWORD; do
      secret=$(openssl rand -hex 32)
      printf '%s=%s\n' "$name" "$secret"
    done
    printf 'RELAY_MASTER_KEY_ID=local-1\nRELAY_MASTER_KEY_B64='
    openssl rand -base64 32
    if [[ $state == .relay-internal ]]; then
      printf 'INTERNAL_WORKER_PASSWORD='
      openssl rand -hex 32
      printf 'RELAY_SERVICE_SUBNET=172.30.%s.0/24\n' "$octet"
    fi
  } > "$state/initial"
  unset secret
  mv "$state/initial" "$config"
fi
[[ -f $config && ! -L $config ]] || fail 'Missing managed credentials. Recover the original installation state.'
case $(uname -s) in
  MINGW*|MSYS*) ;;
  *) [[ $(stat -c %a "$config") == 600 ]] || fail 'Require private credentials 0600' ;;
esac
project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
[[ $project =~ ^${prefix}[0-9a-f]{20}$ ]] || fail 'Invalid managed project identity'
[[ -z ${RELAY_EXPECTED_PROJECT:-} || $RELAY_EXPECTED_PROJECT == "$project" ]] || fail 'Scheduled project mismatch'
if [[ $state == .relay-internal && $fresh == no && $action != setup ]]; then
  # A checkout update must not switch the watchdog or backup to an uninstalled image.
  # RC1 predates the version marker. Only recognize this project's exact RC1 tag.
  if [[ -f $state/installed-version ]]; then
    installed=$(cat "$state/installed-version")
  elif [[ $(docker inspect --type container -f '{{.Config.Image}}' "$project-api-1" 2>/dev/null | tr -d '\r' || true) == "$project-app:v0.2.0-rc.1" ]]; then
    installed=v0.2.0-rc.1
  else
    installed=$version
  fi
  if [[ $installed != "$version" ]]; then
    [[ $installed == v0.2.0-rc.1 && $version == v0.2.0-rc.2 ]] || fail 'Incompatible installed version'
    [[ $action != enable && $action != journal-init ]] || fail 'Run internal-setup for a planned upgrade first'
    version=$installed
    export RELAY_MANAGED_VERSION="$version"
  fi
fi
volume=${project}_pgdata
fingerprint=$(sha256sum < "$config")
fingerprint=${fingerprint%% *}
if [[ $fresh == yes ]]; then
  if docker volume inspect "$volume" >/dev/null 2>&1; then fail 'Refusing existing volume'; fi
  docker volume create --label "relay.local.config=$fingerprint" "$volume" >/dev/null
fi
binding=$(docker volume inspect --format '{{index .Labels "relay.local.config"}}' "$volume" 2>/dev/null | tr -d '\r') ||
  fail 'Managed volume missing. Check Docker context and recovery records.'
[[ $binding == "$fingerprint" ]] || fail 'Volume and configuration do not match. Restore the original credentials.'
dc() {
  docker compose --env-file "$config" -p "$project" -f compose.yaml -f deploy/local/compose.yaml "${extra[@]}" "$@"
}
if [[ $state == .relay-internal && $action != apply && $action != setup ]]; then
  if [[ -d $journal || -e $state/journal-enabled ]]; then journal_config; fi
fi
dc config -q || fail 'Invalid managed Compose configuration'
doctor() {
  dc exec -T postgres pg_isready -q -U postgres -d relay || fail 'PostgreSQL unavailable'
  dc exec -T api /bin/relay-api healthcheck || fail 'API unavailable'
  dc exec -T api /bin/relay-api readycheck || fail 'API database or migration check failed'
  dc exec -T api /bin/relay-api metricscheck || fail 'API metrics unavailable'
  dc exec -T worker /bin/relay-worker healthcheck || fail 'Worker unavailable'
  if [[ $state == .relay-internal ]]; then
    dc exec -T worker /bin/relay-worker readycheck || fail 'Internal worker unavailable'
    dc exec -T worker /bin/relay-worker metricscheck || fail 'Internal worker metrics unavailable'
    if [[ -d $journal ]]; then dc exec -T journal /bin/journal ready || fail 'Journal unavailable'; fi
  elif dc exec -T worker /bin/relay-worker readycheck >/dev/null 2>&1; then
    fail 'Unexpected dispatch readiness in local mode'
  fi
  for service in api worker; do
    reported=$(dc exec -T "$service" "/bin/relay-$service" --version | tr -d '\r')
    [[ $reported == "relay-$service $version" ]] || fail 'Unexpected binary version. Review upgrade procedure.'
  done
  address=$(dc port api 8080 | tr -d '\r')
  [[ $address =~ ^127\.0\.0\.1:[0-9]+$ ]] || fail 'Expected loopback API port'
  printf 'Relay %s  http://%s\n' "$version" "$address"
  if [[ $state == .relay-internal ]]; then
    printf 'Internal worker ready. Docker network %s_receivers\n' "$project"
  else
    echo 'PostgreSQL, API readiness and metrics OK. Worker healthy, dispatch disabled.'
  fi
}
if [[ $state == .relay-internal ]]; then
  if [[ $action != restore && -e $state/restoring ]]; then fail 'Incomplete restore. Keep this installation offline.'; fi
  source deploy/internal/laptop.sh
  case "$action" in
    journal-init) journal_init; exit 0 ;;
    journal-sync) journal_sync; exit 0 ;;
    enable|disable|status|scheduled-backup|reconcile) laptop_action; exit 0 ;;
    stop) pause_laptop; dc stop; exit 0 ;;
    backup-full) source deploy/internal/recovery.sh; pause_laptop; full_backup; exit 0 ;;
    restore) finish_restore; exit 0 ;;
    setup|start|restart|apply) internal_action; rm -f "$state/paused"; exit 0 ;;
    list|cert) internal_action; exit 0 ;;
  esac
fi
case "$action" in
  setup|start|restart)
    if [[ $action == setup ]]; then dc build migrate; fi
    if [[ $action == restart ]]; then dc stop; fi
    dc up --no-build -d --wait --wait-timeout 90 api worker
    doctor
    ;;
  stop) dc stop ;;
  doctor) doctor ;;
  tenant)
    read -r -p 'Tenant name: ' name
    [[ -n $name ]] || fail 'Expected a tenant name'
    dc run --rm --no-deps -T admin tenant create "$name"
    ;;
  key|revoke)
    if [[ $action == key ]]; then
      [[ -t 0 && -t 1 ]] || fail 'Key creation requires an interactive terminal'
    fi
    read -r -p 'Tenant UUID: ' tenant
    if [[ $action == key ]]; then
      dc run --rm --no-deps admin key create "$tenant"
    else
      read -r -p 'Key UUID to revoke: ' key
      dc run --rm --no-deps -T admin key revoke "$tenant" "$key"
    fi
    ;;
  backup) source deploy/local/backup.sh ;;
esac
