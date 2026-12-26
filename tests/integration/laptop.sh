#!/usr/bin/env bash
# Isolated M17 drill. Never restart the Docker daemon or change host tasks.
set +x
set -euo pipefail
umask 077
export MSYS_NO_PATHCONV=1 RELAY_SETUP_PORT=0 RELAY_SETUP_OCTET=84
unset COMPOSE_PROJECT_NAME COMPOSE_PROFILES COMPOSE_FILE COMPOSE_ENV_FILES
unset API_PASSWORD ADMIN_PASSWORD POSTGRES_PASSWORD MIGRATION_PASSWORD INTERNAL_WORKER_PASSWORD
unset RELAY_LOCAL_PORT RELAY_MASTER_KEY_B64 RELAY_MASTER_KEY_ID RELAY_SERVICE_SUBNET
tmp=$(mktemp -d)
mkdir "$tmp/src" "$tmp/archives"
cp -R Dockerfile .dockerignore compose.yaml go.mod go.sum cmd internal db deploy "$tmp/src/"
# PostgreSQL reads these tracked bind mounts as a different UID.
chmod 0644 "$tmp/src/deploy"/{init,roles}.sql "$tmp/src/deploy"/internal/worker.sql
cd "$tmp/src"
state=.relay-internal
config=$state/compose.env
RELAY_MANAGED_VERSION=$(cat internal/version/VERSION)
RELAY_OWNER_UID=$(id -u)
RELAY_OWNER_GID=$(id -g)
export RELAY_MANAGED_VERSION RELAY_OWNER_UID RELAY_OWNER_GID
dc() {
  docker compose --env-file "$config" -p "$project" -f compose.yaml \
    -f deploy/local/compose.yaml -f deploy/internal/compose.yaml "$@"
}
cleanup() {
  if [[ -f $config ]]; then
    project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
    if [[ $project =~ ^relayinternal[0-9a-f]{20}$ ]]; then
      dc down --remove-orphans >/dev/null 2>&1 || true
      docker volume rm "${project}_pgdata" >/dev/null 2>&1 || true
      docker image rm "$project-app:$RELAY_MANAGED_VERSION" >/dev/null 2>&1 || true
    fi
  fi
  cd /
  rm -rf -- "${tmp:?}"
}
trap cleanup EXIT
trap 'echo "laptop drill failed at line $LINENO" >&2' ERR
ops() { bash deploy/local/relay.sh "internal-$1"; }
reject() {
  if ops "$1" > ../rejection 2>&1; then echo "Unexpected success for $1" >&2; exit 1; fi
}
sql() { dc exec -T postgres psql -XAtqw -U postgres -d relay -v ON_ERROR_STOP=1 -c "$1" | tr -d '\r'; }
offline() {
  local running
  running=$(dc ps -q --status running api worker postgres | tr -d '\r')
  [[ -z $running ]]
}
check_limits() {
  local id actual
  id=$(dc ps -q "$1" | tr -d '\r')
  actual=$(docker inspect -f '{{.HostConfig.Memory}} {{.HostConfig.NanoCpus}} {{.HostConfig.RestartPolicy.Name}}' "$id" | tr -d '\r')
  [[ $actual == "$2 $3 no" ]]
}
check_data() {
  ops doctor > ../report
  test "$(sql 'SELECT system_identifier FROM pg_control_system()')" = "$cluster"
  test "$(sql "SELECT count(*) FROM tenants WHERE id='$tenant'")" = 1
}

export RELAY_BACKUP_CERT=../recipient.crt RELAY_BACKUP_DIR=../archives
openssl req -x509 -newkey rsa:3072 -nodes -days 1 -subj /CN=fixture \
  -keyout ../recipient.key -out ../recipient.crt 2>/dev/null
ops setup
project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
[[ $project =~ ^relayinternal[0-9a-f]{20}$ ]]
test "$(cat "$state/installed-version")" = "$RELAY_MANAGED_VERSION"
printf 'unexpected-version\n' > "$state/installed-version"
reject enable
grep -q 'Incompatible installed version' ../rejection
printf '%s\n' "$RELAY_MANAGED_VERSION" > "$state/installed-version"
test ! -e "$state/laptop-enabled"
ops enable
test -f "$state/laptop-enabled"
RELAY_EXPECTED_PROJECT=relayinternal00000000000000000000 reject reconcile
check_limits api 268435456 500000000
check_limits worker 268435456 500000000
check_limits postgres 805306368 1000000000
cluster=$(sql 'SELECT system_identifier FROM pg_control_system()')
tenant=$(printf 'Synthetic M17\n' | ops tenant | tr -d '\r')
[[ $cluster =~ ^[0-9]+$ && $tenant =~ ^[a-f0-9-]{36}$ ]]
check_data
echo 'Runtime CPU, memory, restart policy and readiness verified'

dc kill -s SIGKILL api worker
ops reconcile
check_data
dc kill -s SIGKILL postgres
ops reconcile
check_data
echo 'Watchdog recovered process loss and PostgreSQL crash with the original tenant'

# Simulate the stopped project seen after Docker starts. This does not
# establish Windows login scheduling, Docker Desktop startup or a host reboot.
dc stop
offline
for marker in applying restoring; do
  touch "$state/$marker"
  reject reconcile
  offline
  rm "$state/$marker"
done
mkdir "$state/lock"
reject reconcile
rmdir "$state/lock"
cp "$state/ca.key" ../original.key
cp ../recipient.key "$state/ca.key"
reject reconcile
grep -q 'CA key mismatch' ../rejection
test ! -e "$state/lock"
cp ../original.key "$state/ca.key"
offline
ops reconcile
check_data
echo 'Incomplete changes and lock contention prevented unattended start'

ops scheduled-backup
check_data
ops status > ../status
grep -q 'Last scheduled backup age' ../status
shopt -s nullglob
archives=(../archives/internal-*.tar)
test "${#archives[@]}" = 1
(cd ../archives && sha256sum -c ./*.tar.sha256)
for member in db state; do
  tar -xOf "${archives[0]}" "$member.cms" |
    openssl cms -decrypt -binary -inform DER -inkey ../recipient.key >/dev/null
done
echo 'Scheduled backup authenticated both members and resumed service'
cp "$state/last-backup" ../receipt
sed 's/^[0-9]*/1/' ../receipt > "$state/last-backup"
reject status
cp ../receipt "$state/last-backup"

ops stop
test -f "$state/paused"
ops reconcile
ops scheduled-backup
offline
after=(../archives/internal-*.tar)
test "${#after[@]}" = 1
test "${after[0]}" = "${archives[0]}"
ops start
test ! -e "$state/paused"
check_data
echo 'Operator stop survived both scheduled actions until explicit start'
ops disable
test ! -e "$state/laptop-enabled"
