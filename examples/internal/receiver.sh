#!/usr/bin/env bash
# Run an already-built demo image with its own isolated PostgreSQL ledger.
set +x
set -euo pipefail
export MSYS_NO_PATHCONV=1
name=$1 tenant=$2 ip=$3
[[ $name =~ ^[a-z][a-z0-9-]{0,61}$ && $tenant =~ ^[a-f0-9-]{36}$ ]]
state=.relay-internal
project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$state/compose.env")
[[ $project =~ ^relayinternal[0-9a-f]{20}$ ]]
endpoint=$(awk -v t="$tenant" -v h="$name.relay.internal" '$1==t && $2==h {print $3}' "$state/current/routes" | tr -d '\r')
[[ $endpoint =~ ^[a-f0-9-]{36}$ ]]
base=$(pwd -W 2>/dev/null || pwd)
keys="$state/keys/$tenant/$endpoint"
test -f "$keys/secret"
test -f "$state/tls/$name/server.key"
umask 077
service="$project-$name"
private="$service-private"
data="$service-data"
db="$service-db"
dir=".relay-receivers/$service"
image=postgres:18.7-bookworm@sha256:e742a2668255221388004f3a42b6150a2103f5054ab3a4a93ae9e4f01e551c35
fresh=no
if [[ ! -d .relay-receivers ]]; then
  mkdir .relay-receivers
  fresh=yes
fi
[[ ! -L .relay-receivers && ! -L $dir && ! -L $dir/password ]]
case $(uname -s) in
  MINGW*|MSYS*)
    powershell.exe -NoProfile -NonInteractive -File deploy/local/privacy.ps1 "$fresh" .relay-receivers "$service"
    ;;
  *)
    [[ $(stat -c %a .relay-receivers) == 700 ]]
    if [[ -d $dir ]]; then
      [[ $(stat -c %a "$dir") == 700 && $(stat -c %a "$dir/password") == 600 ]]
    fi
    ;;
esac
if [[ ! -d $dir ]]; then
  mkdir "$dir"
  printf '%s\n' "$tenant" > "$dir/tenant"
  docker network create --internal "$private" >/dev/null
  if docker volume inspect "$data" >/dev/null 2>&1; then
    echo "Unexpected existing receiver database" >&2
    exit 1
  fi
  docker volume create "$data" >/dev/null
  # The random bootstrap password is never mounted in the receiver.
  docker run -d --pull never --name "$db" --network "$private" --network-alias inbox-db \
    -v "$data:/var/lib/postgresql" --entrypoint /bin/bash "$image" -ec '
      POSTGRES_PASSWORD=$(od -An -N32 -tx1 /dev/urandom | tr -d " \n")
      test "${#POSTGRES_PASSWORD}" = 64
      export POSTGRES_PASSWORD
      exec docker-entrypoint.sh postgres
    ' >/dev/null
else
  [[ $(cat "$dir/tenant") == "$tenant" && -s "$dir/password" ]]
  docker volume inspect "$data" >/dev/null
  docker start "$db" >/dev/null
fi
for ((i=0;i<120;i++)); do
  if docker exec "$db" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep .5
done
docker exec "$db" pg_isready -h 127.0.0.1 -U postgres >/dev/null
if [[ ! -e $dir/password ]]; then
  docker exec -i "$db" psql -XqAt -v ON_ERROR_STOP=1 -U postgres 2>/dev/null <<'SQL' | tr -d '\r' > "$dir/bootstrap"
BEGIN;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE ROLE consumer LOGIN;
CREATE TABLE retries(event_id uuid PRIMARY KEY);
CREATE TABLE inbox(event_id uuid PRIMARY KEY, kind text NOT NULL);
CREATE TABLE effects(
  event_id uuid PRIMARY KEY REFERENCES inbox(event_id),
  kind text NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
GRANT SELECT, INSERT ON retries, inbox TO consumer;
GRANT INSERT ON effects TO consumer;
DO $$
DECLARE pw text := replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', '');
BEGIN
  EXECUTE format('ALTER ROLE consumer PASSWORD %L', pw);
  PERFORM set_config('demo.password', pw, true);
END $$;
SELECT current_setting('demo.password');
COMMIT;
SQL
  [[ $(cat "$dir/bootstrap") =~ ^[0-9a-f]{64}$ ]]
  mv "$dir/bootstrap" "$dir/password"
fi
docker run -d --rm --pull never --name "$service" \
  --network "name=${project}_receivers,ip=$ip,alias=$name.relay.internal" --network "$private" \
  --user "$(id -u):$(id -g)" \
  --cap-drop ALL --read-only --security-opt no-new-privileges --sysctl net.ipv4.ip_unprivileged_port_start=0 \
  -v "$base/$dir/password:/run/inbox-password:ro" \
  -v "$base/$state/tls/$name:/tls:ro" -v "$base/$keys:/run/receiver:ro" "$project-receiver"
for ((i=0;i<30;i++)); do
  if docker logs "$service" 2>&1 | grep -q '"msg":"ready"'; then exit 0; fi
  sleep .5
done
echo "Receiver not ready" >&2
exit 1
