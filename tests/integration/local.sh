#!/usr/bin/env bash
# Use only a private copy of the build inputs, a random project and a fresh volume.
set -euo pipefail
umask 077
export MSYS_NO_PATHCONV=1
tmp=$(mktemp -d)
mkdir "$tmp/src" "$tmp/archives"
cp -R Dockerfile .dockerignore compose.yaml go.mod go.sum cmd internal db deploy "$tmp/src/"
# PostgreSQL reads these tracked bind mounts as a different UID.
chmod 0644 "$tmp/src/deploy"/{init,roles}.sql
cd "$tmp/src"
config=.relay-local/compose.env
RELAY_MANAGED_VERSION=$(cat internal/version/VERSION)
export RELAY_MANAGED_VERSION
dc() { docker compose --env-file "$config" -p "$project" -f compose.yaml -f deploy/local/compose.yaml "$@"; }
cleanup() {
  if [[ -f $config ]]; then
    project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
    if [[ $project =~ ^relaylocal[0-9a-f]{20}$ ]]; then
      dc down --remove-orphans >/dev/null 2>&1 || true
      docker volume rm "${project}_pgdata" >/dev/null 2>&1 || true
      docker image rm "${project}-app:$RELAY_MANAGED_VERSION" >/dev/null 2>&1 || true
    fi
  fi
  cd /
  rm -rf -- "${tmp:?}"
}
trap cleanup EXIT
ops() { bash deploy/local/relay.sh "$@"; }
reject() {
  if ops "$@" > ../rejection 2>&1; then echo "Unexpected success for $1" >&2; exit 1; fi
}
reject doctor
RELAY_SETUP_PORT=65536 reject setup
test ! -e .relay-local
printf 'POSTGRES_PASSWORD=sentinel\n' > .env
export RELAY_SETUP_PORT=0 COMPOSE_PROJECT_NAME=unrelated API_PASSWORD=unrelated
ops setup
project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
[[ $project =~ ^relaylocal[0-9a-f]{20}$ ]]
cp "$config" ../original
test "$(cat .env)" = POSTGRES_PASSWORD=sentinel
test "$(grep -Ec '^[A-Z_]+PASSWORD=[a-f0-9]{64}$' "$config")" = 4
test "$(grep 'PASSWORD=' "$config" | cut -d= -f2 | sort -u | wc -l)" = 4
sql() { dc exec -T postgres psql -XAtqw -U postgres -d relay -v ON_ERROR_STOP=1 -c "$1" | tr -d '\r'; }
tenant=$(printf 'Synthetic tenant\n' | ops tenant | tr -d '\r')
[[ $tenant =~ ^[a-f0-9-]{36}$ ]]
reject key </dev/null
test "$(sql 'SELECT count(*) FROM api_keys')" = 0
# The host wrapper must reject pipes. Exercise the actual CLI in a disposable
# container TTY instead and discard the token immediately, retaining only its ID.
admin=$(dc run -d --rm --no-deps --entrypoint /bin/relay-worker admin | tr -d '\r')
key=$(docker exec -t "$admin" /bin/relay-admin key create "$tenant" | cut -d' ' -f1)
docker stop -t 5 "$admin" >/dev/null
[[ $key =~ ^[a-f0-9-]{36}$ ]]
printf '%s\n%s\n' "$tenant" "$key" | ops revoke
test "$(sql 'SELECT count(*) FROM api_keys WHERE revoked_at IS NOT NULL')" = 1
ops setup
cmp "$config" ../original
ops stop
reject doctor
ops start
ops restart
ops doctor > ../report
grep -q 'dispatch disabled' ../report
if cut -d= -f2 "$config" | grep -E '^.{30,}$' | grep -Fqf - ../report; then exit 1; fi
test "$(sql "SELECT count(*) FROM tenants WHERE id='$tenant'")" = 1
mkdir .relay-local/lock
reject start
rmdir .relay-local/lock
printf 'RELAY_LOG_LEVEL=debug\n' >> "$config"
reject setup
cp ../original "$config"
export RELAY_BACKUP_CERT=../recipient.crt RELAY_BACKUP_DIR=../archives
reject backup
openssl req -x509 -newkey rsa:3072 -nodes -days 1 -subj /CN=fixture -keyout ../recipient.key -out ../recipient.crt 2>/dev/null
ops backup
ops backup
test "$(find ../archives -name '*.cms' | wc -l)" = 2
(cd ../archives && sha256sum -c ./*.sha256)
cp ../archives/relay_backup.prom ../previous
RELAY_BACKUP_CERT=../report reject backup
cmp ../previous ../archives/relay_backup.prom
for archive in ../archives/*.cms; do
  openssl cms -decrypt -binary -inform DER -in "$archive" -inkey ../recipient.key |
    dc exec -T -u postgres postgres pg_restore --list > ../catalog
  grep -q 'TABLE DATA public tenants' ../catalog
done
ops stop
dc down >/dev/null
docker volume rm "${project}_pgdata" >/dev/null
reject setup
grep -q 'Managed volume missing' ../rejection
if docker volume inspect "${project}_pgdata" >/dev/null 2>&1; then exit 1; fi
echo 'Managed installation verified repeat setup, diagnosis, restart persistence, credential guards and two encrypted backups'
