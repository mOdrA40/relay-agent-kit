#!/usr/bin/env bash
# Disposable source and recovery installations. Neither uses the checkout's state.
set +x
set -euo pipefail
umask 077
export MSYS_NO_PATHCONV=1 RELAY_SETUP_PORT=0 RELAY_SETUP_OCTET=82
unset COMPOSE_PROJECT_NAME COMPOSE_PROFILES API_PASSWORD ADMIN_PASSWORD POSTGRES_PASSWORD MIGRATION_PASSWORD
unset RELAY_LOCAL_PORT RELAY_MASTER_KEY_B64 RELAY_MASTER_KEY_ID RELAY_SERVICE_SUBNET INTERNAL_WORKER_PASSWORD
tmp=$(mktemp -d)
state=.relay-internal
config=$state/compose.env
RELAY_MANAGED_VERSION=$(cat internal/version/VERSION)
RELAY_OWNER_UID=$(id -u)
RELAY_OWNER_GID=$(id -g)
export RELAY_MANAGED_VERSION RELAY_OWNER_UID RELAY_OWNER_GID
dc() { docker compose --env-file "$config" -p "$project" -f compose.yaml -f deploy/local/compose.yaml -f deploy/internal/compose.yaml "$@"; }
identity() { sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config"; }
cleanup() {
  for dir in source bad-digest bad-key restored; do
    cd "$tmp/$dir" || continue
    [[ -f $config ]] || continue
    project=$(identity)
    [[ $project =~ ^relayinternal[0-9a-f]{20}$ ]] || continue
    docker rm -fv "$project-orders" "$project-orders-db" >/dev/null 2>&1 || true
    docker network rm "$project-orders-private" >/dev/null 2>&1 || true
    dc down --remove-orphans >/dev/null 2>&1 || true
    docker volume rm "${project}_pgdata" "$project-orders-data" >/dev/null 2>&1 || true
    docker image rm "$project-app:$RELAY_MANAGED_VERSION" "$project-receiver" >/dev/null 2>&1 || true
  done
  cd /
  rm -rf -- "${tmp:?}"
}
trap cleanup EXIT
trap 'echo "internal recovery test failed at line $LINENO" >&2' ERR
ops() { bash deploy/local/relay.sh "internal-$1"; }
reject() {
  if ops "$1" > ../rejection 2>&1; then echo "Unexpected success for $1" >&2; exit 1; fi
}
sql() { dc exec -T postgres psql -XAtqw -U postgres -d relay -v ON_ERROR_STOP=1 -c "$1" | tr -d '\r'; }
publish() {
  local port
  port=$(dc port api 8080 | tr -d '\r' | cut -d: -f2)
  RELAY_INTERNAL_PORT=$port RELAY_EXAMPLE_TOKEN_FILE=../token ../payment.exe payment.batch recovery
}
mkdir "$tmp/archives"
for dir in source bad-digest bad-key restored; do
  mkdir "$tmp/$dir"
  cp -R Dockerfile .dockerignore compose.yaml go.mod go.sum cmd internal db deploy examples "$tmp/$dir/"
  # PostgreSQL reads these tracked bind mounts as a different UID.
  chmod 0644 "$tmp/$dir/deploy"/{init,roles}.sql "$tmp/$dir/deploy"/internal/worker.sql
done
cd "$tmp/source"
export RELAY_BACKUP_CERT=../recipient.crt RELAY_BACKUP_DIR=../archives RELAY_RECOVERY_KEY=../recipient.key
openssl req -x509 -newkey rsa:3072 -nodes -days 1 -subj /CN=fixture -keyout ../recipient.key -out ../recipient.crt 2>/dev/null
openssl genrsa -out ../other.key 3072 2>/dev/null
go build -o ../payment.exe ./examples/internal/payment
ops setup
project=$(identity)
[[ $project =~ ^relayinternal[0-9a-f]{20}$ ]]
source_project=$project
cluster=$(sql 'SELECT system_identifier FROM pg_control_system()')
tenant=$(printf 'Recovery\n' | ops tenant | tr -d '\r')
[[ $tenant =~ ^[a-f0-9-]{36}$ ]]
printf 'rlk_%s' "$(openssl rand -base64 32 | tr '+/' '-_' | tr -d '=')" > ../token
digest=$(sha256sum < ../token)
sql "INSERT INTO api_keys(tenant_id,token_digest) VALUES ('$tenant',decode('${digest%% *}','hex'))"
printf 'orders\n' | ops cert
printf '[{"tenant_id":"%s","url":"https://orders.relay.internal/hooks","ip":"172.30.82.10","event_types":["payment.batch"]}]\n' "$tenant" > "$state/services.json"
ops apply
endpoint=$(awk '{print $3}' "$state/current/routes" | tr -d '\r')
[[ $endpoint =~ ^[a-f0-9-]{36}$ ]]
dc stop worker
receipt=$(publish)
[[ $receipt == *" 1" ]]
test "$(sql 'SELECT state FROM deliveries')" = pending
secret="$state/keys/$tenant/$endpoint/secret"
mv "$secret" "$state/held"
reject backup-full
printf 'whsec_%s' "$(openssl rand -base64 32)" > "$secret"
reject backup-full
mv "$state/held" "$secret"
test -z "$(ls -A ../archives)"
echo 'Missing and mismatched signing keys refused'
dc up --no-build --no-deps -d --wait --wait-timeout 90 api
ops backup-full > ../receipt
test -z "$(dc ps -q --status running api worker | tr -d '\r')"
read -r RELAY_RECOVERY_SHA256 name < <(tail -n 1 ../receipt)
export RELAY_RECOVERY_SHA256 RELAY_RECOVERY_ARCHIVE="../archives/$name"
[[ $RELAY_RECOVERY_SHA256 =~ ^[0-9a-f]{64}$ && -s $RELAY_RECOVERY_ARCHIVE ]]
digest=$(sha256sum < "$RELAY_RECOVERY_ARCHIVE")
test "${digest%% *}" = "$RELAY_RECOVERY_SHA256"
reject restore
printf 'AfterBackup\n' | ops tenant >/dev/null
dc down

cd "$tmp/bad-digest"
cp "$RELAY_RECOVERY_ARCHIVE" ../damaged
printf 'tamper' >> ../damaged
RELAY_RECOVERY_ARCHIVE=../damaged reject restore
test ! -e "$config"
cd "$tmp/bad-key"
RELAY_RECOVERY_KEY=../other.key reject restore
test ! -e "$config"
echo 'Existing installation, damaged archive and wrong key refused'

cd "$tmp/restored"
started=$SECONDS
ops restore
project=$(identity)
[[ $project =~ ^relayinternal[0-9a-f]{20}$ && $project != "$source_project" ]]
test "$(sql 'SELECT system_identifier FROM pg_control_system()')" != "$cluster"
test "$(sql 'SELECT count(*) FROM tenants')" = 1
test "$(sql 'SELECT state FROM deliveries')" = pending
test -z "$(dc ps -q --status running api worker | tr -d '\r')"
for item in services.json current ca.crt ca.key keys tls; do
  diff -qr "../source/$state/$item" "$state/$item"
done
echo "Independent database and private state restored in $((SECONDS-started))s, dispatch still stopped"
docker build -q -f examples/internal/receiver/Dockerfile -t "$project-receiver" .
docker network inspect "${project}_receivers" >/dev/null
bash examples/internal/receiver.sh orders "$tenant" 172.30.82.10
ops start
test "$(publish)" = "$receipt"
for _ in {1..45}; do
  if [[ $(sql 'SELECT state FROM deliveries') == succeeded ]]; then break; fi
  sleep 0.5
done
test "$(sql 'SELECT state FROM deliveries')" = succeeded
test "$(docker exec "$project-orders-db" psql -XAtqw -U postgres -d postgres -c 'SELECT count(*) FROM effects' | tr -d '\r')" = 1
echo "Recovered API key, idempotent receipt and signed pending delivery verified in $((SECONDS-started))s"
