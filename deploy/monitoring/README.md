# Private Relay monitoring

Run `sh deploy/monitoring/check.sh` from the repository root. The
[Prometheus image](https://prometheus.io/download/) supplies promtool
3.17.0 ([Apache-2.0](https://github.com/prometheus/prometheus/blob/v3.17.0/LICENSE)).
The validator uses a pinned digest, read-only configuration, temporary
storage and no container network. It checks syntax and synthetic alert
transitions. It does not launch a monitoring service or send notifications.

## Single deployment

The sample assumes all three scrape targets share Prometheus's network
namespace. Run the API with its default probe address and dispatch with
`RELAY_METRICS_ADDR=127.0.0.1:9091`. Provide a private node exporter
on 127.0.0.1:9100 with its textfile collector enabled. Start an installed
Prometheus from this directory with private storage outside the checkout.

```sh
prometheus --config.file=prometheus.yml --web.listen-address=127.0.0.1:9092 \
  --storage.tsdb.path=/var/lib/prometheus-relay
```

For separate containers use collectors sharing each target's network
namespace, preserving the job and instance labels in a private monitoring
system. Loopback on the host cannot scrape another container's loopback.
Never expose probes to public ingress. The local health-only worker is
supposed to alert for missing queue statistics. Test notification routing
separately with an approved internal Alertmanager before relying on paging.
This rule set assumes one deployment per Prometheus and one backup source.

## Interpretation

- Scrape failures or a missing job for two minutes need operator attention.
  A successful scrape alone cannot establish database readiness. Probe
  `/readyz` in the same private namespace.
- Oldest due lag over 60 seconds for five minutes signals backlog. Use
  the maximum across workers sharing a database. Investigate missing
  queue statistics separately from an empty queue.
- Database errors and permanent delivery failures use five-minute counter
  increases. The publish alert estimates p95 from successful POST
  histogram buckets. It can differ from k6 end-to-end timing.
- Under a daily schedule, alert after 26 hours without a successful
  backup, when the timestamp is missing or more than five minutes in
  the future. Publish `relay_backup_last_success_timestamp_seconds` in
  Unix seconds. Never advance it for a failed backup. A recent timestamp
  alone does not demonstrate recoverability.
- Investigate less than 15% free filesystem capacity for ten minutes.
  Monitor the actual database, WAL and archive volumes on their hosts.
  Node metrics from a different machine cannot describe those disks.

These thresholds are starting points. Review against the deployment's
recovery objectives and measured traffic. See the [operational
runbook](../../docs/runbooks/OPERATIONS.md) for recovery actions.
