#!/bin/sh
# Only run against locally rebuilt candidates after release-check.
set -eu
version=$(cat internal/version/VERSION)
dist="dist/$version"
pg=$(awk '$1 == "image:" && $2 ~ /^postgres:.*@sha256:/ {print $2}' compose.yaml)
test -n "$pg"
(cd "$dist" && sha256sum -c SHA256SUMS)
tmp=$(mktemp -d)
id=''
cleanup() {
  if test -n "$id"; then docker stop -t 2 "$id" >/dev/null 2>&1 || true; fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
for os in linux windows; do
  archive="$dist/relay-$version-$os-amd64.zip"
  unzip -tq "$archive"
  ext=''
  if test "$os" = windows; then ext=.exe; fi
  # Exact allowlist. Do not accidentally distribute a fixture or local secrets.
  printf '%s\n' THIRD_PARTY_NOTICES.txt docs/release/INSTALL.md docs/contracts/API.md \
    docs/contracts/openapi.yaml examples/publish/main.go examples/publish/README.md \
    "bin/relay-admin$ext" "bin/relay-api$ext" "bin/relay-worker$ext" > "$tmp/expected"
  unzip -Z1 "$archive" > "$tmp/actual"
  diff -u "$tmp/expected" "$tmp/actual"
done
kit="$dist/relay-$version-laptop-windows-amd64.zip"
unzip -tq "$kit"
unzip -Z1 "$kit" > "$tmp/kit-files"
if grep -E '(^/|\\|(^|/)(\.\.|\.git|\.relay[^/]*|\.env[^/]*)($|/)|\.(key|pem|tar|cms|crt|dump)$)' "$tmp/kit-files"; then
  echo 'Unsafe laptop kit member' >&2
  exit 1
fi
test "$(grep '^bin/' "$tmp/kit-files")" = bin/relay-laptop.exe
unzip -q "$kit" -d "$tmp/kit"
(
  cd "$tmp/kit"
  test "$(cat internal/version/VERSION)" = "$version"
  test -s docs/release/LAPTOP-INSTALL.md
  test -s .dockerignore
  test -s bin/relay-laptop.exe
  test -s deploy/recovery/backup.sh
  for file in deploy/local/*.sh deploy/internal/*.sh deploy/recovery/backup.sh; do bash -n "$file"; done
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -tags=internaldelivery -trimpath -buildvcs=false -o ./built/ ./cmd/... ./internal/cmd/...
)
unzip -q "$dist/relay-$version-linux-amd64.zip" -d "$tmp"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -o "$tmp/demo" "$tmp/examples/publish/main.go"
export MSYS_NO_PATHCONV=1
id=$(docker run --rm -d --network none --user postgres --tmpfs /tmp:rw,exec,mode=1777 --entrypoint sleep "$pg" 120)
tar -C "$tmp" -cf - bin demo | docker exec -i "$id" tar -C /tmp -xf -
docker exec -i "$id" bash -eu -s -- "$version" <<'SH'
umask 077
cd /tmp
chmod +x bin/* demo
export PATH="/tmp/bin:$PATH"
for binary in relay-api relay-admin relay-worker; do
  test "$("$binary" --version)" = "$binary $1"
done
# Trust authentication only inside this single-user, network-disabled fixture.
initdb -D /tmp/pg -A trust >/dev/null
pg_ctl -D /tmp/pg -l /tmp/db.log -o "-k /tmp" -w start
sql() { psql -XAtqw -h /tmp -v ON_ERROR_STOP=1 -c "$1"; }
for role in relay_migrate relay_admin relay_api relay_worker; do
  sql "CREATE ROLE $role LOGIN"
  printf 'postgres://%s@127.0.0.1/postgres?sslmode=disable\n' "$role" > "$role"
done
sql 'GRANT CREATE ON SCHEMA public TO relay_migrate'
DATABASE_URL_FILE=/tmp/relay_migrate relay-admin migrate --local-grants
export DATABASE_URL_FILE=/tmp/relay_admin
tenant=$(relay-admin tenant create package-test)
# Seed a digest without weakening the interactive-only key creation command.
export RELAY_EXAMPLE_TOKEN_FILE=/tmp/token
printf 'rlk_%s' "$(openssl rand -base64 32 | tr '+/' '-_' | tr -d '=')" > token
digest=$(sha256sum < token)
key=$(sql "INSERT INTO api_keys(tenant_id,token_digest) VALUES ('$tenant',decode('${digest%% *}','hex')) RETURNING id")
openssl rand -base64 32 > master
DATABASE_URL_FILE=/tmp/relay_api RELAY_MASTER_KEY_ID=demo RELAY_MASTER_KEY_B64_FILE=/tmp/master relay-api &
api=$!
for attempt in {1..15}; do
  if relay-api readycheck >/dev/null 2>&1; then break; fi
  sleep 1
done
relay-api readycheck
./demo
test "$(sql 'SELECT count(*) FROM events')" = 1
test "$(sql 'SELECT count(*) FROM deliveries')" = 0
relay-admin key revoke "$tenant" "$key"
if ./demo >rejected 2>&1; then exit 1; fi
grep -Fxq 'publish returned HTTP 401' rejected
kill -TERM "$api"
wait "$api"
pg_ctl -D /tmp/pg -m fast -w stop
echo 'Package smoke passed with one committed event, no deliveries and revoked key rejection'
SH
