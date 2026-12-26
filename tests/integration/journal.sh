#!/usr/bin/env bash
# M20 end-to-end check with a throwaway Git history, cluster and recovery key.
set +x
set -euo pipefail
umask 077
export MSYS_NO_PATHCONV=1 RELAY_SETUP_PORT=0 RELAY_SETUP_OCTET=86
unset COMPOSE_PROJECT_NAME COMPOSE_PROFILES COMPOSE_FILE COMPOSE_ENV_FILES
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE RELAY_EXPECTED_PROJECT
tmp=$(mktemp -d)
state=.relay-internal
config=$state/compose.env
export RELAY_MANAGED_VERSION=$(cat internal/version/VERSION)
export RELAY_OWNER_UID=$(id -u) RELAY_OWNER_GID=$(id -g)
dc() {
  docker compose --env-file "$config" -p "$project" -f compose.yaml -f deploy/local/compose.yaml -f deploy/internal/compose.yaml "$@"
}
cleanup() {
  for dir in source restored; do
    cd "$tmp/$dir" || continue
    [[ -f $config ]] || continue
    project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
    [[ $project =~ ^relayinternal[0-9a-f]{20}$ ]] || continue
    dc down --remove-orphans >/dev/null 2>&1 || true
    docker volume rm "${project}_pgdata" >/dev/null 2>&1 || true
    docker image rm "$project-app:$RELAY_MANAGED_VERSION" >/dev/null 2>&1 || true
  done
  cd /
  rm -rf -- "${tmp:?}"
}
trap cleanup EXIT
trap 'echo "M20 drill failed at line $LINENO" >&2' ERR
for dir in source restored; do
  mkdir "$tmp/$dir"
  cp -R Dockerfile .dockerignore compose.yaml go.mod go.sum cmd internal db deploy "$tmp/$dir/"
  # PostgreSQL reads these tracked bind mounts as a different UID.
  chmod 0644 "$tmp/$dir/deploy"/{init,roles}.sql "$tmp/$dir/deploy"/internal/worker.sql
done
mkdir "$tmp/archives" "$tmp/media"
cd "$tmp/source"
export RELAY_BACKUP_CERT=../recipient.crt RELAY_BACKUP_DIR=../archives RELAY_RECOVERY_KEY=../recipient.key
openssl req -x509 -newkey rsa:3072 -nodes -days 1 -subj /CN=fixture -keyout ../recipient.key -out ../recipient.crt 2>/dev/null
ops() { bash deploy/local/relay.sh "internal-$1"; }
commit_fixture() { git -c core.hooksPath=/dev/null -c user.name=Fixture -c user.email=fixture@example.invalid commit --no-gpg-sign --allow-empty -qm "$1"; }
check_events() {
  local got
  for _ in {1..20}; do
    got=$(dc exec -T postgres psql -XAtqw -U postgres -d relay -c "SELECT count(*), count(*) FILTER (WHERE state='succeeded') FROM deliveries" | tr -d '\r')
    [[ $got != "$1|$1" ]] || return 0
    sleep .5
  done
  echo "Unexpected delivery totals $got" >&2
  return 1
}
git init -q -b dev
commit_fixture first
ops setup
project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
ops journal-init
check_events 1
if ops journal-init > ../denial 2>&1; then exit 1; fi
commit_fixture second
touch "$state/laptop-enabled"
ops reconcile
ops journal-sync
check_events 2
test "$(cat "$state/journal/cursor")" = "$(git rev-parse HEAD)"
test "$(find "$state/journal/entries" -name '*.json' | wc -l)" = 2
ops backup-full > ../receipt
read -r RELAY_RECOVERY_SHA256 name < <(tail -n 1 ../receipt)
cp "../archives/$name" ../media/
export RELAY_RECOVERY_SHA256 RELAY_RECOVERY_ARCHIVE="../media/$name"
dc down --remove-orphans
cd "$tmp/restored"
ops restore
project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
test ! -e "$state/journal-enabled"
diff -qr "../source/$state/journal" "$state/journal"
ops start
check_events 2
git clone -q --local ../source ../history
cp -R ../history/.git .
commit_fixture third
ops journal-sync
check_events 3
test "$(find "$state/journal/entries" -name '*.json' | wc -l)" = 3
echo 'Journal deduplication, copied archive restore and post-restore signed delivery passed'
