#!/bin/sh
# Configuration and synthetic rule tests only. No scrape or notifications.
set -eu
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")"
root=$(pwd)
case "$(uname -s)" in
  MINGW*|MSYS*) root=$(pwd -W) ;;
esac
image=$(cat image.txt)
promtool() {
  docker run --rm --network none --read-only --tmpfs /tmp:rw,noexec,nosuid,nodev --cap-drop ALL \
    -v "$root:/rules:ro" -w /rules --entrypoint /bin/promtool "$image" "$@"
}
promtool check config prometheus.yml
promtool test rules relay.test.yml
