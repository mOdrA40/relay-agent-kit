# Sourced by the Compose test, which owns the disposable stack and credentials.
wp=$(openssl rand -hex 32)
token="rlk_$(openssl rand -base64 32 | tr '+/' '_-' | tr -d '=\r\n')"
dc exec -T postgres psql -Xq -v ON_ERROR_STOP=1 -U postgres -d relay \
  -v tenant="$tenant" -v token="$token" -v pass="$wp" <<'SQL'
ALTER ROLE relay_worker LOGIN PASSWORD :'pass';
INSERT INTO api_keys(tenant_id,token_digest) VALUES (:'tenant',sha256(convert_to(:'token','UTF8')));
WITH e AS (
    INSERT INTO endpoints(id,tenant_id,url,signing_key_version,master_key_id,encrypted_secret,nonce)
    VALUES(gen_random_uuid(),:'tenant','https://hooks.relay-demo.com/lifecycle',1,'test-1',
           decode(repeat('11',48),'hex'),decode(repeat('22',12),'hex'))
    RETURNING id,tenant_id
)
INSERT INTO endpoint_subscriptions(tenant_id,endpoint_id,event_type)
SELECT e.tenant_id,e.id,k FROM e CROSS JOIN
  (VALUES ('fixture.success'),('fixture.retry'),('fixture.reject'),('fixture.crash')) types(k);
SQL
release_sql() {
  dc exec -T postgres psql -XAtq -v ON_ERROR_STOP=1 -U postgres -d relay "$@" | tr -d '\r'
}
publish_fixture() {
  kind=$1
  result=$(curl --noproxy '*' -fsS --max-time 5 -H "Authorization: Bearer $token" \
    -H 'Content-Type: application/json' -H "Idempotency-Key: release-$kind" \
    --data "{\"type\":\"fixture.$kind\",\"data\":{}}" "http://$port/v1/events")
  case "$result" in *'"delivery_count":1'*) ;; *) exit 1 ;; esac
}
for kind in success retry reject; do
  publish_fixture "$kind"
done
docker build --target integration-worker -t "$fixture_image" .
start_fixture() {
  RELAY_TEST_RELEASE_FIXTURE="$1" \
  DATABASE_URL="postgres://relay_worker:$wp@postgres:5432/relay?sslmode=disable" \
  docker run -d --name "$fixture" --network "${project}_default" \
    --env RELAY_TEST_RELEASE_FIXTURE --env DATABASE_URL "$fixture_image" simulate >/dev/null
}
wait_release() {
  tries=0
  until test "$(release_sql -c "$1")" = "$2"; do
    tries=$((tries+1))
    if test "$tries" -ge 30; then
      echo 'timed out waiting for the lifecycle fixture' >&2
      return 1
    fi
    sleep 1
  done
}
start_fixture lifecycle
wait_release "SELECT count(*) FROM deliveries d JOIN events e ON e.tenant_id=d.tenant_id AND e.id=d.event_id
  WHERE (e.event_type='fixture.retry' AND d.state='succeeded' AND d.attempt_count>=2)
    OR (e.event_type='fixture.success' AND d.state='succeeded')
    OR (e.event_type='fixture.reject' AND d.state='dead')" 3
publish_fixture crash
# A committed started attempt proves the process reserved this job.
wait_release "SELECT count(*) FROM deliveries d JOIN events e ON e.tenant_id=d.tenant_id AND e.id=d.event_id
  WHERE e.event_type='fixture.crash' AND d.state='in_flight' AND d.attempt_count=1" 1
recovery_started=$(date +%s)
docker kill "$fixture" >/dev/null
test "$(docker inspect -f '{{.State.ExitCode}}' "$fixture")" = 137
docker container rm "$fixture" >/dev/null
# Advance only the disposable job lease so the second process can reap it.
release_sql -c "UPDATE deliveries d SET lease_expires_at=clock_timestamp()-interval '1 second'
  FROM events e WHERE e.tenant_id=d.tenant_id AND e.id=d.event_id AND e.event_type='fixture.crash' AND d.state='in_flight'"
start_fixture success
source_id=$(release_sql -c "SELECT d.id FROM deliveries d JOIN events e ON e.tenant_id=d.tenant_id AND e.id=d.event_id
  WHERE e.event_type='fixture.reject' AND d.state='dead' AND d.generation=0")
test "${#source_id}" = 36
result=$(curl --noproxy '*' -fsS --max-time 5 -H "Authorization: Bearer $token" \
  -H 'Idempotency-Key: release-replay' -X POST "http://$port/v1/deliveries/$source_id/replay")
case "$result" in *'"generation":1'*) ;; *) exit 1 ;; esac
wait_release "SELECT count(*) FROM delivery_attempts a JOIN deliveries d ON a.tenant_id=d.tenant_id AND a.delivery_id=d.id
  JOIN events e ON e.tenant_id=d.tenant_id AND e.id=d.event_id
  WHERE e.event_type='fixture.crash' AND a.attempt_no=1 AND a.outcome='ambiguous'" 1
wait_release "SELECT count(*) FROM deliveries d JOIN events e ON e.tenant_id=d.tenant_id AND e.id=d.event_id
  WHERE d.state='succeeded' AND ((e.event_type='fixture.crash' AND d.attempt_count=2)
    OR (e.event_type='fixture.reject' AND d.generation=1))" 2
echo "Recovery after SIGKILL and fixture lease advancement: $(($(date +%s)-recovery_started)) seconds"
docker stop --time 25 "$fixture" >/dev/null
docker container rm "$fixture" >/dev/null
echo 'Release fixture verified publish, success, retry, dead, replay, SIGKILL and ambiguous lease recovery'
