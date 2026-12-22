# Relay production runbook

Use [ADR-0002](../adr/0002-production.md) and the standalone
[production Compose file](../../compose.production.yaml). Run commands from
the repository root on a secured Linux host. This is an operator procedure.
Do not combine the file with the local Compose stack.
Before accepting traffic, follow the [monitoring and recovery runbook](RECOVERY.md)
and verify alert delivery, independent backup custody and a timed restore.

## Configuration before startup

1. Preload a reviewed release image, verify its digest against the release
   record and set RELAY_IMAGE to its full repository@sha256 digest reference.
   Compose never pulls it. The template requires a value but does not verify
   image provenance. Replace all examples in [production.env.example](../../deploy/production.env.example)
   in a protected file outside the checkout, for example /etc/relay/production.env.
   Use a clean deployment shell. Shell variables can override file values.
2. Create four independent PostgreSQL URLs, one per login. Sole permitted
   query parameters are sslmode=verify-full and sslrootcert=/run/secrets/db_ca.
   Use a DNS name or IP covered by the server certificate. Percent-encode
   reserved password characters. Supply the trusted CA bundle separately.
   Example format using a non-secret placeholder:

   ```text
   postgresql://relay_api:REPLACE@db.example.invalid:5432/relay?sslmode=verify-full&sslrootcert=/run/secrets/db_ca
   ```

   Keep the driver environment clear of PG connection overrides. Restrict
   server access to the approved networks and require TLS and SCRAM logins.
   Each new API and worker connection checks the session identity, TLS,
   role attributes and memberships, database and public schema CREATE
   privileges, primary status, writable transaction mode, fsync, full-page
   writes and synchronous local commit. Production API and worker pools
   set `search_path` to `pg_catalog, public, pg_temp` on connection.
   Monitor changes during existing sessions separately. Check actual
   grants and admission with a signed canary before routing traffic.
   See [PostgreSQL certificate verification](https://www.postgresql.org/docs/18/libpq-ssl.html).
3. Provision the same canonical base64 32-byte master key and matching ID
   for API, worker and endpoint rotation. Use a secret manager or protected
   file system. Keep an encrypted recovery copy separately. Do not replace
   this key while encrypted endpoints or backups still depend on it.
   Migration needs only its URL and CA. The admin template mounts the
   master key for rotation. Restrict access to this profile and its terminal.
4. Use absolute source paths, trusted parent directories and regular
   single-line secret files up to 8192 bytes with optional LF or CRLF.
   Allow UID 65532 to read them, preferably mode 0400. Linux rejects
   permissions beyond 0640. Group read requires a trusted group. Verify
   effective ownership inside the deployment, including user namespace
   mappings. [Compose file secrets](https://docs.docker.com/reference/compose-file/services/#secrets)
   rely on host file access. Do not place credentials in the env file,
   source tree, image, shell arguments or logs. Recreate affected services
   after rotating credentials or replacing bind-mounted files.
5. Set pool budgets across replicas, leaving capacity for migrations,
   maintenance and monitoring. Use [startup limits](OPERATIONS.md#configuration-and-startup).
   Validate private metrics and readiness for each service independently.

## Network controls before activation

Run the [M9 rehearsal](../TESTING.md#m9-local-https-staging) before
staging promotion. This local check leaves real ingress, egress, DNS and
remote receiver verification to the authorized target environment.

- Terminate TLS on the host reverse proxy with a trusted certificate and
  forward only API paths to 127.0.0.1 on RELAY_API_PORT. Disable request
  body and authorization logging, apply rate limits and cap request bodies
  at 256 KiB. Reject plaintext ingress. Keep the API bridge exclusive to
  trusted workloads. Never publish database or probe ports. Probes bind
  to container loopback. A scraper needs access to that network namespace.
- Pre-create RELAY_EGRESS_NETWORK with enforced default-deny policy for
  both IPv4 and IPv6. Allow only the approved resolver and database at
  their designated addresses and ports, and approved public HTTPS on TCP
  443. Block metadata, local, private, organization and management ranges
  before any broad allow. Cover forwarded traffic, host routes and other
  containers. Populate RELAY_EGRESS_DENY_CIDRS with actual canonical
  organization prefixes. Template documentation ranges provide no site
  protection. An external Docker bridge alone does not apply these rules.
- Verify effective firewall decisions and logs with approved synthetic
  fixtures in staging. Inspect routes after network changes. Do not start
  dispatch if either IP family or internal destinations are unprotected.
  Explicitly targeting worker activates its profile even without --profile.
  Limit Docker access to trusted operators.

## Migration and launch

Use an isolated PostgreSQL 18 database owned by a separate DBA. Provision
relay_migrate, relay_admin, relay_api and relay_worker as dedicated LOGIN
roles without memberships, elevated attributes or database CREATE. Remove
PUBLIC CREATE on schema public. Grant CONNECT on the database and USAGE
on public to each. Only relay_migrate needs CREATE on public and must own
all migrated tables. Review existing grants and default privileges first.
The grants script checks specific sensitive permissions and rejects drift.
It does not revoke unexpected rights or replace a full ACL review.

Back up and rehearse restore first. On upgrades stop admission and drain
the worker. The following function selects only the production manifest.

```sh
relay_compose() {
  docker compose --env-file /etc/relay/production.env -f compose.production.yaml "$@"
}
relay_compose --profile dispatch --profile admin config -q
relay_compose run --rm --no-deps migrate
```

Stop on any nonzero exit. Use a separate protected psql service definition
for relay_migrate with verified TLS to the same database. Execute the grants
from this checkout so the relative include resolves.

```sh
PGSERVICE=relay_migrate psql -X --single-transaction -v ON_ERROR_STOP=1 -f deploy/production-grants.sql
relay_compose up -d --no-deps --wait api
relay_compose exec -T api /bin/relay-api readycheck
```

After network verification and explicit deployment approval, enable dispatch.
The separate commands skip dependencies because migration and grants already
completed. Do not start a fresh deployment with an undifferentiated compose up.

```sh
relay_compose --profile dispatch up -d --no-deps --wait worker
relay_compose exec -T worker /bin/relay-worker readycheck
```

Verify the approved synthetic signed HTTPS flow and retry behavior, monitor
queue age, errors, disk and pool saturation, then evaluate production admission.
Record the tested capacity and recovery time. Keep customer traffic disabled
until those checks, full-instance restore and ingress/egress evidence pass.

## Failure and rollback

On unhealthy startup, stop admission and dispatch. Check role, schema,
hostnames, CA validity, clock and secret permissions without printing secrets.
Preserve the database and master key. Revert to the last verified digest
only if compatible with the current schema. Otherwise forward-fix or use the
reviewed [restore procedure](OPERATIONS.md) with explicit approval. Reconcile
ambiguous deliveries and consumer deduplication before resuming traffic.
