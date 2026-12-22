#!/usr/bin/env bash
# Managed local stack only. Never source credentials as shell code.
set +x
set -euo pipefail
umask 077
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")/../.."
fail() { printf '%s\n' "$*" >&2; exit 1; }
action=${1:-}
case "$action" in
  setup|start|stop|restart|doctor|tenant|key|revoke|backup) ;;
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
state=.relay-local
config=$state/compose.env
version=$(cat internal/version/VERSION)
export RELAY_MANAGED_VERSION="$version"
fresh=no
if [[ ! -e $state && ! -L $state ]]; then
  [[ $action == setup ]] || fail 'No managed installation. Run make setup first.'
  port=${RELAY_SETUP_PORT:-8080}
  [[ $port =~ ^(0|[1-9][0-9]{0,4})$ && $port -le 65535 ]] || fail 'Invalid RELAY_SETUP_PORT'
  mkdir "$state"
  fresh=yes
fi
[[ -d $state && ! -L $state ]] || fail 'Unsafe installation directory'
mkdir "$state/lock" 2>/dev/null || fail 'Installation locked. Check for a running operation.'
trap 'rmdir "$state/lock"' EXIT

case $(uname -s) in
  MINGW*|MSYS*)
    powershell.exe -NoProfile -NonInteractive -File deploy/local/privacy.ps1 "$fresh" ||
      fail 'Managed installation requires a private Windows directory'
    ;;
  *) [[ $(stat -c %a "$state") == 700 ]] || fail 'Require private installation directory 0700' ;;
esac

if [[ $fresh == yes ]]; then
  project=relaylocal$(openssl rand -hex 10)
  {
    printf 'COMPOSE_PROJECT_NAME=%s\nRELAY_LOCAL_PORT=%s\n' "$project" "$port"
    for name in POSTGRES_PASSWORD MIGRATION_PASSWORD API_PASSWORD ADMIN_PASSWORD; do
      secret=$(openssl rand -hex 32)
      printf '%s=%s\n' "$name" "$secret"
    done
    printf 'RELAY_MASTER_KEY_ID=local-1\nRELAY_MASTER_KEY_B64='
    openssl rand -base64 32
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
[[ $project =~ ^relaylocal[0-9a-f]{20}$ ]] || fail 'Invalid managed project identity'
volume=${project}_pgdata
fingerprint=$(sha256sum < "$config")
fingerprint=${fingerprint%% *}
if [[ $fresh == yes ]]; then
  docker volume create --label "relay.local.config=$fingerprint" "$volume" >/dev/null
fi
binding=$(docker volume inspect --format '{{index .Labels "relay.local.config"}}' "$volume" 2>/dev/null | tr -d '\r') ||
  fail 'Managed volume missing. Check Docker context and recovery records.'
[[ $binding == "$fingerprint" ]] || fail 'Volume and configuration do not match. Restore the original credentials.'
dc() {
  docker compose --env-file "$config" -p "$project" -f compose.yaml -f deploy/local/compose.yaml "$@"
}
dc config -q || fail 'Invalid managed Compose configuration'
doctor() {
  dc exec -T postgres pg_isready -q -U postgres -d relay || fail 'PostgreSQL unavailable'
  dc exec -T api /bin/relay-api healthcheck || fail 'API unavailable'
  dc exec -T api /bin/relay-api readycheck || fail 'API database or migration check failed'
  dc exec -T api /bin/relay-api metricscheck || fail 'API metrics unavailable'
  dc exec -T worker /bin/relay-worker healthcheck || fail 'Worker unavailable'
  if dc exec -T worker /bin/relay-worker readycheck >/dev/null 2>&1; then
    fail 'Unexpected dispatch readiness in local mode'
  fi
  for service in api worker; do
    reported=$(dc exec -T "$service" "/bin/relay-$service" --version | tr -d '\r')
    [[ $reported == "relay-$service $version" ]] || fail 'Unexpected binary version. Review upgrade procedure.'
  done
  address=$(dc port api 8080 | tr -d '\r')
  [[ $address =~ ^127\.0\.0\.1:[0-9]+$ ]] || fail 'Expected loopback API port'
  printf 'Relay %s  http://%s\nPostgreSQL, API readiness and metrics OK. Worker healthy, dispatch disabled.\n' "$version" "$address"
}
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
