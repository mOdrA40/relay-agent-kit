# Sourced by deploy/local/relay.sh with the managed project lock held.
init_internal() {
  mkdir "$state"/{current,candidate,keys,tls}
  printf '[]\n' > "$state/services.json"
  openssl req -x509 -newkey rsa:3072 -nodes -days 365 -subj /CN=Relay-Local-CA \
    -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign' \
    -keyout "$state/ca.key" -out "$state/ca.crt" 2>/dev/null
  chmod 755 "$state/current"
}
issue_cert() {
  local name dir
  read -r -p 'Service label: ' name
  [[ $name =~ ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ ]] || fail 'Invalid service name'
  dir="$state/tls/$name"
  mkdir "$dir" || fail 'Choose a new service name. Existing certificates are never replaced.'
  openssl req -new -newkey rsa:2048 -nodes -subj "/CN=$name.relay.internal" \
    -keyout "$dir/server.key" -out "$dir/request.csr" 2>/dev/null
  printf 'basicConstraints=critical,CA:FALSE\nsubjectAltName=DNS:%s.relay.internal\nextendedKeyUsage=serverAuth\n' "$name" > "$dir/extensions"
  openssl x509 -req -days 90 -in "$dir/request.csr" -CA "$state/ca.crt" -CAkey "$state/ca.key" \
    -set_serial "0x$(openssl rand -hex 16)" -extfile "$dir/extensions" -out "$dir/server.crt"
  openssl verify -CAfile "$state/ca.crt" -verify_hostname "$name.relay.internal" "$dir/server.crt"
}
internal_action() {
  if [[ $fresh == yes ]]; then init_internal; fi
  case "$action" in
    cert) issue_cert; return ;;
    list) cat "$state/current/routes"; return ;;
    setup) dc build migrate ;;
    restart) dc stop ;;
  esac
  if [[ $action == setup || $action == apply ]]; then
    # Validate a private snapshot before pausing admission or dispatch.
    for item in services.json ca.crt; do
      [[ -f $state/$item && ! -L $state/$item ]] || fail 'Missing registry or CA'
      cp "$state/$item" "$state/candidate/$item"
    done
    dc run --rm --no-deps -T registry validate
    dc stop api worker
    touch "$state/applying"
    dc up -d --wait --wait-timeout 90 postgres
    dc run --rm --no-deps -T migrate
    dc run --rm --no-deps -T registry > "$state/candidate/routes"
    for item in services.json ca.crt routes; do
      cp "$state/candidate/$item" "$state/current/$item"
      chmod 644 "$state/current/$item"
    done
    if [[ -d $journal ]]; then journal_config; fi
    rm "$state/applying"
    cat "$state/current/routes"
  else
    [[ ! -e $state/applying && -f $state/current/routes ]] || fail 'Complete internal-apply before starting'
    dc up -d --wait --wait-timeout 90 postgres
  fi
  journal_up
  dc up -d --no-build --no-deps --wait --wait-timeout 90 api worker
  doctor
  if [[ $action == setup ]]; then
    printf '%s\n' "$version" > "$state/version.new"
    mv -f "$state/version.new" "$state/installed-version"
  fi
}
