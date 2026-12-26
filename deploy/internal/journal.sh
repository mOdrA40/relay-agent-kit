# Sourced only under Relay's installation lock. No Git hook or background agent.
journal=$state/journal
journal_network() {
  local subnet
  subnet=$(sed -n 's/^RELAY_SERVICE_SUBNET=//p' "$config")
  [[ $subnet =~ ^172\.30\.[0-9]{1,3}\.0/24$ ]] || fail 'Invalid journal subnet'
  export RELAY_JOURNAL_IP="${subnet%.0/24}.20"
}
journal_config() {
  [[ -d $journal && ! -L $journal && -d $journal/entries && ! -L $journal/entries ]] || fail 'Missing journal state'
  local tenant endpoint
  tenant=$(cat "$journal/identity/tenant")
  [[ $tenant =~ ^[a-f0-9-]{36}$ ]] || fail 'Invalid journal tenant'
  endpoint=$(awk -v t="$tenant" '$1==t && $2=="journal.relay.internal" {print $3}' "$state/current/routes" | tr -d '\r')
  [[ $endpoint =~ ^[a-f0-9-]{36}$ && -s $state/keys/$tenant/$endpoint/secret ]] || fail 'Missing journal route'
  journal_network
  export RELAY_JOURNAL_TENANT=$tenant RELAY_JOURNAL_ENDPOINT=$endpoint
  extra+=(-f deploy/internal/journal.yaml)
}
journal_up() {
  if [[ -d $journal ]]; then
    dc up -d --no-deps --no-build --pull never --wait --wait-timeout 60 journal
  fi
}
journal_head() {
  git --no-replace-objects rev-parse --verify 'refs/heads/dev^{commit}'
}
journal_init() {
  local head tenant
  [[ ! -e $journal && ! -e $state/tls/journal && ! -e $state/applying && ! -e $state/paused &&
     ! -s $state/current/routes && $(tr -d '[:space:]' < "$state/services.json") == '[]' ]] ||
    fail 'Journal initialization requires a running installation with an empty registry'
  head=$(journal_head)
  [[ $head =~ ^[0-9a-f]{40}$ ]] || fail 'Missing local dev branch'
  doctor
  dc build migrate
  journal_network
  mkdir "$journal" "$journal/entries"
  dc run --rm --no-deps -T journalkey
  tenant=$(cat "$journal/identity/tenant")
  [[ $tenant =~ ^[a-f0-9-]{36}$ && -s $journal/identity/key-id ]] || fail 'Invalid journal identity'
  issue_cert <<< journal
  printf '[{"tenant_id":"%s","url":"https://journal.relay.internal/hooks","ip":"%s","event_types":["git.commit"]}]\n' \
    "$tenant" "$RELAY_JOURNAL_IP" > "$journal/services.new"
  mv "$journal/services.new" "$state/services.json"
  printf '%s\n' "$head" > "$journal/first"
  action=apply
  internal_action
  touch "$state/journal-enabled"
  journal_sync
}
journal_sync() {
  local head last first commits sha code port i count=0
  [[ -d $journal && ! -e $state/paused && ! -e $state/applying && -s $journal/identity/header ]] ||
    fail 'Journal unavailable or installation paused'
  head=$(journal_head)
  first=$(cat "$journal/first")
  [[ $head =~ ^[0-9a-f]{40}$ && $first =~ ^[0-9a-f]{40}$ ]] || fail 'Invalid Git history'
  if [[ -f $journal/cursor ]]; then
    last=$(cat "$journal/cursor")
    [[ $last =~ ^[0-9a-f]{40}$ && -s $journal/entries/$last.json ]] || fail 'Journal cursor has no receipt'
    if [[ $last == "$head" ]]; then echo 'Journal up to date'; return; fi
    git --no-replace-objects merge-base --is-ancestor "$last" "$head" || fail 'Git history diverged. Review cursor.'
    commits=$(git --no-replace-objects rev-list --first-parent --reverse "$last..$head")
  else
    commits=$first
  fi
  port=$(dc port api 8080 | tr -d '\r')
  [[ $port =~ ^127\.0\.0\.1:[0-9]+$ ]] || fail 'Expected loopback publisher'
  for sha in $commits; do
    [[ $sha =~ ^[0-9a-f]{40}$ ]] || fail 'Invalid Git commit'
    # Never pass tokens in argv or follow redirects. Retry the same key
    # until the signed receiver has recorded a durable receipt.
    code=$(curl -q --noproxy '*' -sS --max-time 6 --max-filesize 4096 -o "$journal/response" -w '%{http_code}' \
      -H "@$journal/identity/header" -H 'Content-Type: application/json' -H "Idempotency-Key: git-$sha" \
      -d '{"type":"git.commit","data":{"project":"relay-agent-kit","commit":"'"$sha"'"}}' \
      "http://$port/v1/events")
    [[ $code == 202 ]] && grep -Eq '"delivery_count":[[:space:]]*1[,}]' "$journal/response" ||
      fail 'Journal event rejected or unexpected route count'
    rm "$journal/response"
    for ((i=0;i<40;i++)); do
      [[ ! -s $journal/entries/$sha.json ]] || break
      sleep .25
    done
    [[ -s $journal/entries/$sha.json ]] || fail 'Journal receipt pending. Retry sync.'
    printf '%s\n' "$sha" > "$journal/next"
    mv -f "$journal/next" "$journal/cursor"
    count=$((count+1))
    if (( count >= 20 )); then break; fi
  done
  echo "Journal receipts confirmed: $count"
}
