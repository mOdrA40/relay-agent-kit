#!/usr/bin/env bash
# Run an already-built demo image with just its own two read-only mounts.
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
docker run -d --rm --pull never --name "$project-$name" --network "${project}_receivers" \
  --ip "$ip" --network-alias "$name.relay.internal" --user "$(id -u):$(id -g)" \
  --cap-drop ALL --read-only --security-opt no-new-privileges --sysctl net.ipv4.ip_unprivileged_port_start=0 \
  -v "$base/$state/tls/$name:/tls:ro" -v "$base/$keys:/run/receiver:ro" "$project-receiver"
