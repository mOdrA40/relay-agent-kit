#!/usr/bin/env bash
# Exercise the actual Windows entry point, without installing any scheduled tasks.
set +x
set -euo pipefail
umask 077
export MSYS_NO_PATHCONV=1 RELAY_SETUP_PORT=0 RELAY_SETUP_OCTET=85
case $(uname -s) in MINGW*|MSYS*) ;; *) echo 'Requires Git Bash on Windows' >&2; exit 1 ;; esac
tmp=$(mktemp -d)
mkdir "$tmp"/{src,operator,appdata}
if [[ ${1:-} == --kit ]]; then
  version=$(cat internal/version/VERSION)
  zip="relay-$version-laptop-windows-amd64.zip"
  (cd "dist/$version" && grep -F "  $zip" SHA256SUMS | sha256sum -c -)
  export RELAY_TEST_KIT="$(pwd -W)/dist/$version/$zip"
  export RELAY_TEST_EXTRACT="$(cd "$tmp/src" && pwd -W)"
  powershell.exe -NoProfile -NonInteractive -Command 'Expand-Archive -LiteralPath $env:RELAY_TEST_KIT -DestinationPath $env:RELAY_TEST_EXTRACT -ErrorAction Stop'
  test -s "$tmp/src/bin/relay-laptop.exe"
  test -s "$tmp/src/.dockerignore"
  test ! -e "$tmp/src/.relay-internal"
  test "$(cat "$tmp/src/internal/version/VERSION")" = "$version"
else
  cp -R Dockerfile .dockerignore compose.yaml go.mod go.sum cmd internal db deploy relay.ps1 "$tmp/src/"
fi
cd "$tmp/src"
config=.relay-internal/compose.env
export RELAY_MANAGED_VERSION="$(cat internal/version/VERSION)"
export RELAY_OWNER_UID="$(id -u)" RELAY_OWNER_GID="$(id -g)"
export DOCKER_CONTEXT=desktop-linux
export DOCKER_CONFIG="${DOCKER_CONFIG:-$USERPROFILE/.docker}"
cleanup() {
  if [[ -f $config ]]; then
    project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
    if [[ $project =~ ^relayinternal[0-9a-f]{20}$ ]]; then
      docker compose --env-file "$config" -p "$project" -f compose.yaml -f deploy/local/compose.yaml \
        -f deploy/internal/compose.yaml down --remove-orphans >/dev/null 2>&1 || true
      docker volume rm "${project}_pgdata" >/dev/null 2>&1 || true
      docker image rm "$project-app:$RELAY_MANAGED_VERSION" >/dev/null 2>&1 || true
    fi
  fi
  cd /
  rm -rf -- "${tmp:?}"
}
trap cleanup EXIT
trap 'echo "Windows laptop test failed at line $LINENO" >&2' ERR
ps() {
  USERPROFILE="$(cd ../operator && pwd -W)" LOCALAPPDATA="$(cd ../appdata && pwd -W)" \
    powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File relay.ps1 "$@"
}
ps internal-setup
project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' "$config")
[[ $project =~ ^relayinternal[0-9a-f]{20}$ ]]
ps internal-enable
# Simulate a missed first trigger in this newly created project. No real
# scheduler, clock, installation or archive outside the fixture is changed.
test ! -e .relay-internal/last-backup
test ! -e .relay-internal/backup-due
touch -d '3 days ago' .relay-internal/laptop-enabled
ps internal-reconcile -ExpectedProject "$project"
test -s .relay-internal/last-backup
test ! -e .relay-internal/backup-due
test ! -e .relay-internal/paused
read -r _ digest name < .relay-internal/last-backup
archive="../appdata/Relay-Archives-$project/$name"
key="../operator/.relay-recovery-$project/recipient.key"
actual=$(sha256sum < "$archive")
[[ ${actual%% *} == "$digest" ]]
for member in db state; do
  tar -xOf "$archive" "$member.cms" | openssl cms -decrypt -binary -inform DER -inkey "$key" >/dev/null
done
cp .relay-internal/last-backup ../first-receipt
ps internal-scheduled-backup -ExpectedProject "$project"
ps internal-reconcile -ExpectedProject "$project"
cmp ../first-receipt .relay-internal/last-backup
archives=(../appdata/Relay-Archives-"$project"/internal-*.tar)
test "${#archives[@]}" = 1
test ! -e .relay-internal/backup-due
echo 'Missed slot recovered once, late trigger and repeated watchdog deduplicated'
if ps internal-reconcile -ExpectedProject relayinternal00000000000000000000 > ../reject 2>&1; then exit 1; fi
ps internal-doctor
echo 'Windows protected backup, project guard and readiness verified'
