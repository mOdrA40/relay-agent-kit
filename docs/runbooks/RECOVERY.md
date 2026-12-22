# Monitoring, backup and disaster recovery

Use [ADR-0004](../adr/0004-recovery.md) with the [production rollout](PRODUCTION.md).
The local drill needs Linux containers and a POSIX shell. Production
backup and restore scripts run on an operator-controlled Linux host with
Bash, GNU coreutils, flock, OpenSSL 3 with CMS and PostgreSQL 18 client
tools. No scheduled task is installed by the drill.

## Rehearsal on a laptop

Run `make monitoring-check` and `make recovery` from the repo root.
On Windows use Git Bash tools on PATH and `mingw32-make`. Pulling the
pinned images and building binaries may require Internet access. Test
traffic stays inside a network-disabled namespace. No database URL, real
backup directory, public webhook or hosted service is required.

The drill starts with the M9 history, adds an unattempted synthetic event
and backs it up with dispatch stopped. A second marker committed after
the dump demonstrates the snapshot boundary. The source cluster stops.
The API must remain live but lose readiness. A separate data directory,
system identifier, database and freshly provisioned role passwords replace
the source. The rehearsal rejects a failed dump, an altered archive,
wrong private key, unsafe connection settings, a system database, an
occupied restore target and a mismatched Relay master key. It checks
migration metadata, privileges, delivery constraints, attempts, idempotent
republish and the signed HTTPS response after recovery.

The reported backup age is an upper bound from before dump start to
simulated failure. API time is measured from just before source shutdown
to successful readiness on the replacement. Signed recovery time includes
the verification test and reconciliation. These are measured intervals
for tiny fixtures. Hardware loss, operator response and archive retrieval
are outside those measurements.

## Monitoring

Use the [scrape and rule configuration](../../deploy/monitoring/README.md)
and [dashboard](../../deploy/dashboards/README.md). Keep all listeners
private. Check live API and worker scrapes and an independent readiness
probe. The rehearsal uses Prometheus in the same isolated network
namespace as both processes. The node exporter job is deliberately
unavailable in that namespace. Disk and backup alerts have synthetic rule
tests. In the target environment, verify node exporter filesystem coverage
and its textfile collector with the real archive job. Wire an approved
Alertmanager and test both alert and resolution delivery to the on-call
operator before relying on paging.

## Preparing scheduled backups

1. Agree on recovery point (RPO) and recovery time (RTO) objectives. A
   daily example can lose an entire day or more if a job fails. Set the
   interval, stale alert and retry policy accordingly. Measure restore
   time with representative data before promising an objective.
2. Use a dedicated trusted backup identity with sufficient read access
   to dump every Relay table, sequence and schema object. Use a local
   PostgreSQL socket in a trusted directory or a single TLS host with
   hostname verification. Configure a private PGPASSFILE with mode 0600.
   Do not use the API, worker or admin role for full backups. Do not set
   PGSERVICE or PGHOSTADDR. Use a clean service environment and no shell
   tracing. Store the following settings outside the checkout.
3. Provision an approved dedicated RSA recovery certificate and matching
   private key using your organization's key management procedure. Verify
   the certificate fingerprint before use. The writer has the public
   certificate only. Keep the private key offline and protect it separately
   from Relay master keys and encrypted archives. Retain the matching keys
   and key IDs for every retained snapshot. Never include them in a dump.
4. Create a private, durable archive directory supporting hard links,
   locking and filesystem sync. Create a dedicated textfile directory
   readable by the collector. Use a trusted setgid group for the collector
   to read 0640 metric files. Never allow unrelated users to write either
   directory. The writer requires no Docker daemon access.

Example Linux job environment, with placeholders to replace before use:

```sh
export PGHOST=db.example.invalid PGPORT=5432 PGDATABASE=relay PGUSER=relay_backup
export PGSSLMODE=verify-full PGSSLROOTCERT=/etc/relay/db_ca
export PGPASSFILE=/etc/relay/backup.pgpass PGCONNECT_TIMEOUT=10
export RELAY_BACKUP_CERT=/etc/relay/recovery.crt
export RELAY_BACKUP_DIR=/srv/relay/archives
export RELAY_TEXTFILE_DIR=/var/lib/relay-collector
bash deploy/recovery/backup.sh
```

The script runs [pg_dump](https://www.postgresql.org/docs/18/app-pgdump.html)
in custom format and streams directly to [OpenSSL CMS](https://docs.openssl.org/3.0/man1/openssl-cms/).
A successful run emits one SHA-256 digest and unique archive filename.
Record that receipt together with the source, UTC time, schema version,
release digest and master key ID in a separate authenticated, append-only
inventory. A digest supplied by an untrusted archive store cannot establish
origin. Copy the encrypted archive to independent immutable storage,
verify the remote digest, and monitor that copy separately. The success
metric covers local creation only. A collector or inventory failure can
leave a complete archive even if the job returned nonzero. Investigate
the exit status and inventory before retrying.

The scripts suppress raw pg_dump and pg_restore diagnostics because
database errors can include row data. On a generic failure, check the
job stage, access rights, free space, transaction mode and client version.
Keep server logs restricted and review PostgreSQL error logging separately.
Do not enable shell tracing or forward raw database logs to alert channels.

For automation, schedule the command daily under the dedicated account
with an approved scheduler. Example crontab using a protected wrapper that
loads the above settings and records the receipt:

```cron
15 2 * * * /usr/local/sbin/relay-backup-job
```

Set the scheduler timezone deliberately. Bound runtime and alert on any
nonzero exit. Verify the second run produces a distinct archive. Keep at
least one independently tested recovery point while applying the approved
retention policy. No automatic deletion runs here. Periodically inspect
abandoned partial files after crashes. Exercise restores after upgrades
and key rotation.

## Recovering an instance

1. Freeze ingress and dispatch. Fence the original database and workers
   against rejoining. Record the incident time, latest trusted receipt,
   expected missing window and any requests with unknown outcomes.
2. Provision a clean, isolated PostgreSQL 18 cluster with matching support
   for the source encoding, locales and extensions. Recreate database
   logins with new credentials, schema access and ownership prerequisites
   as in the production runbook. Create a fresh database from template0.
   A logical dump omits cluster globals, host configuration and key files.
   Do not run migrations into the empty target before restoring.
3. Verify the cluster identity independently. Use a restricted recovery
   session with sufficient privileges to restore owners and ACLs. Obtain
   the encrypted archive and the SHA-256 value from independent trusted
   sources. Treat archive contents as executable SQL. Use a private
   encrypted scratch filesystem or tmpfs sized for ciphertext and the
   decrypted custom archive. Supply the private key through a temporary,
   tightly protected file readable noninteractively. Do not expose keys
   or passwords in command arguments, terminal output or logs.

```sh
export PGHOST=recovery.example.invalid PGPORT=5432 PGDATABASE=relay_recovered
export PGUSER=restore_operator PGPASSFILE=/etc/relay/restore.pgpass
export PGSSLMODE=verify-full PGSSLROOTCERT=/etc/relay/db_ca PGCONNECT_TIMEOUT=10
export RELAY_RECOVERY_KEY=/run/secrets/backup-recovery.key
export RELAY_RECOVERY_TMP=/mnt/encrypted/relay-scratch
bash deploy/recovery/restore.sh "$ARCHIVE" "$TRUSTED_SHA256" relay_recovered
```

4. Require exit zero. The script validates the receipt, decrypts before
   use, checks the archive list and database name, rejects existing
   user schemas and public relations, functions or types, then uses
   [pg_restore](https://www.postgresql.org/docs/18/app-pgrestore.html)
   in one transaction without clean. Keep the target inaccessible to
   concurrent writers. These guards cannot identify every database object
   or prove the right host was selected. On interruption inspect scratch
   storage for remaining plaintext and follow the secure disposal policy.
   Never retry on top of a partially populated or live database.
5. Recheck Goose version, table ownership, grants, tenant constraints,
   event and delivery counts and attempt history. Verify the matching
   master key can decrypt a protected test endpoint before enabling sends.
   Restore API and worker secret files with the new DSNs. Check private
   readiness and metrics and perform an approved isolated signed canary.
6. Reconcile post-snapshot commits with publishers. Replayed work may
   duplicate external effects. Preserve idempotency keys and exact bytes.
   A lost event absent from the snapshot may receive a new ID on republish.
   Coordinate business-level deduplication with consumers. Preserve
   in-flight tokens for lease recovery. Never bulk reset attempts.
7. After operator approval, resume dispatch and admission gradually.
   Watch queue age, retry outcomes, free storage, database errors and
   new backups. Record actual RPO and RTO, deviations and corrective
   work. Keep the former cluster fenced until disposition is approved.
