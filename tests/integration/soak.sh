#!/usr/bin/env bash
# One disposable M22 sample. Only the installed images are reused.
set +x
set -euo pipefail
umask 077
export MSYS_NO_PATHCONV=1
[[ $# == 1 && $1 =~ ^relayinternal[0-9a-f]{20}$ ]] || exit 2
live=$1
[[ ${DOCKER_CONTEXT:-} == desktop-linux && -z ${DOCKER_HOST:-} ]] || exit 2
[[ $(docker context inspect desktop-linux -f '{{.Endpoints.docker.Host}}' | tr -d '\r') == npipe:////./pipe/dockerDesktopLinuxEngine ]] || exit 2
unset COMPOSE_PROJECT_NAME COMPOSE_PROFILES COMPOSE_FILE COMPOSE_ENV_FILES
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY
unset API_PASSWORD ADMIN_PASSWORD POSTGRES_PASSWORD MIGRATION_PASSWORD INTERNAL_WORKER_PASSWORD
unset RELAY_LOCAL_PORT RELAY_MASTER_KEY_B64 RELAY_MASTER_KEY_ID RELAY_SERVICE_SUBNET
unset RELAY_METRICS_ADDR RELAY_DB_TIMEOUT RELAY_DB_MAX_CONNS RELAY_LOG_LEVEL
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0
version=$(cat internal/version/VERSION)
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ ]] || exit 2
image="$live-app:$version"
image_id=$(docker image inspect -f '{{.Id}}' "$image" | tr -d '\r')
[[ $image_id =~ ^sha256:[0-9a-f]{64}$ ]]
for service in api worker journal; do
  ref=$(docker inspect --type container -f '{{index .Config.Labels "com.docker.compose.project"}} {{.Image}} {{.State.Health.Status}}' "$live-$service-1" | tr -d '\r')
  [[ $ref == "$live $image_id healthy" ]]
done

project="relayinternal$(openssl rand -hex 10)"
[[ $project =~ ^relayinternal[0-9a-f]{20}$ && $project != "$live" ]]
volume="${project}_pgdata"
digest=''
state=.relay-internal
config=$state/compose.env
export RELAY_MANAGED_VERSION="$version" RELAY_OWNER_UID="$(id -u)" RELAY_OWNER_GID="$(id -g)"
extra=()
dc() {
  # Production setup requests a build. This probe never builds, tags or pulls.
  if [[ $1 == build ]]; then [[ $# == 2 && $2 == migrate ]]; return; fi
  docker compose --env-file "$config" -p "$project" -f compose.yaml -f deploy/local/compose.yaml \
    -f deploy/internal/compose.yaml "${extra[@]}" -f fixture.yaml "$@"
}
cleanup() {
  local rc=$? binding
  trap - EXIT
  set +e
  if [[ -n ${digest:-} ]]; then
    binding=$(docker volume inspect -f '{{index .Labels "relay.soak.owner"}}' "$volume" | tr -d '\r')
    if [[ $binding == "$digest" && $PWD == "$tmp" && $project != "$live" ]]; then
      dc down --timeout 10 --remove-orphans >/dev/null 2>&1 || rc=1
      docker volume rm "$volume" >/dev/null || rc=1
    else
      rc=1
    fi
  fi
  cd / || exit 1
  rm -rf -- "${tmp:?}" || rc=1
  if [[ $rc == 0 ]]; then echo 'SOAK_OK events=2 deliveries=2 effects=2'; fi
  exit "$rc"
}
tmp=$(mktemp -d)
trap cleanup EXIT
trap 'echo "M22 probe failed at line $LINENO" >&2' ERR
trap 'exit 1' INT TERM HUP
mkdir -p "$tmp/deploy"/{local,internal}
cp compose.yaml "$tmp/"
cp deploy/{init,roles}.sql "$tmp/deploy/"
cp deploy/local/{compose.yaml,privacy.ps1} "$tmp/deploy/local/"
cp deploy/internal/{compose.yaml,journal.yaml,worker.sql} "$tmp/deploy/internal/"
source deploy/internal/functions.sh
source deploy/internal/journal.sh
cd "$tmp"
tmp=$PWD
chmod 0644 deploy/{init,roles}.sql deploy/internal/worker.sql
mkdir "$state"
powershell.exe -NoProfile -NonInteractive -File deploy/local/privacy.ps1 yes "$state"
{
  printf 'COMPOSE_PROJECT_NAME=%s\nRELAY_LOCAL_PORT=0\nRELAY_SERVICE_SUBNET=172.30.88.0/24\n' "$project"
  for key in POSTGRES_PASSWORD MIGRATION_PASSWORD API_PASSWORD ADMIN_PASSWORD INTERNAL_WORKER_PASSWORD; do
    secret=$(openssl rand -hex 32)
    printf '%s=%s\n' "$key" "$secret"
  done
  printf 'RELAY_MASTER_KEY_ID=soak-1\nRELAY_MASTER_KEY_B64='
  openssl rand -base64 32
} > "$config"
unset secret
cat > fixture.yaml <<EOF
services:
  postgres:
    pull_policy: never
  migrate:
    image: $image
    build: !reset null
  api: &runtime
    image: $image
  worker: *runtime
  journalkey: *runtime
  registry: *runtime
  verify: *runtime
  admin: *runtime
EOF
# Include the receiver override only after the private publisher creates its route.
sed -i "s|^    image: .*|    image: $image|" deploy/internal/journal.yaml
dc config -q
digest=$(sha256sum < "$config")
digest=${digest%% *}
docker volume create --label "relay.soak.owner=$digest" "$volume" >/dev/null
[[ $(docker volume inspect -f '{{index .Labels "relay.soak.owner"}}' "$volume" | tr -d '\r') == "$digest" ]]
fail() { exit 1; }
doctor() {
  for svc in api worker; do
    [[ $(docker inspect --type container -f '{{.Image}} {{.State.Health.Status}}' "$project-$svc-1" | tr -d '\r') == "$image_id healthy" ]]
  done
}
commit_fixture() {
  git -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.invalid commit --allow-empty --no-gpg-sign -qm "$1"
  git rev-parse HEAD
}
git init -q -b dev
first_sha=$(commit_fixture first)
fresh=yes
action=setup
internal_action >/dev/null
fresh=no
journal_init >/dev/null
second_sha=$(commit_fixture second)
journal_sync >/dev/null
entries="$journal/entries"
sha256sum "$entries"/*.json > receipts
# Simulate a publisher crash after acceptance but before cursor persistence.
printf '%s\n' "$first_sha" > "$journal/cursor"
journal_sync >/dev/null
[[ $(cat "$journal/cursor") == "$second_sha" ]]
sha256sum -c receipts >/dev/null
[[ $(find "$entries" -name '*.json' | wc -l) == 2 ]]
tenant=$(cat "$journal/identity/tenant")
[[ $tenant =~ ^[a-f0-9-]{36}$ ]]
for sha in "$first_sha" "$second_sha"; do
  [[ $sha =~ ^[a-f0-9]{40}$ ]]
  event=$(sed -n 's/.*"webhook_id":"\([a-f0-9-]*\)".*/\1/p' "$entries/$sha.json")
  [[ $event =~ ^[a-f0-9-]{36}$ ]]
  grep -Fq "\"commit\":\"$sha\"" "$entries/$sha.json"
  for _ in {1..15}; do
    result=$(dc exec -T postgres psql -XAtqw -U postgres -d relay -v ON_ERROR_STOP=1 -c "
      SELECT (SELECT count(*) FROM events), (SELECT count(*) FROM deliveries), count(*)
      FROM events e JOIN deliveries d ON (e.tenant_id,e.id)=(d.tenant_id,d.event_id)
      WHERE e.tenant_id='$tenant' AND e.idempotency_key='git-$sha' AND e.id='$event'
        AND d.state='succeeded'" | tr -d '\r')
    [[ $result != '2|2|1' ]] || break
    sleep .5
  done
  [[ $result == '2|2|1' ]]
done
