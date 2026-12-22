# Relay operations dashboard

1. Use a private Prometheus data source scoped to one Relay database and
   its processes. Use jobs `relay-api`, `relay-worker` and `relay-node`
   as in the [monitoring configuration](../monitoring/). The worker must
   run dispatch to expose queue metrics. The health-only local worker
   cannot provide them.
2. In Grafana, [import a dashboard](https://grafana.com/docs/grafana/latest/visualizations/dashboards/build-dashboards/import-dashboards/)
   from [relay.json](relay.json). Select the Prometheus data source at
   the **Relay Prometheus** prompt. Change the UID if another dashboard
   already uses `relay-operations`. The file uses the classic JSON model
   and built-in stat and time series panels.
3. Confirm that all three scrape and collector indicators show **OK**.
   Check the Prometheus target list against the expected replica count.
   A missing target can disappear from an aggregate. Probe each private
   `/readyz` separately before enabling traffic.
4. Verify **Backup age** against the last successful backup. It uses the
   oldest reported `relay_backup_last_success_timestamp_seconds` across
   the node exporter job. The display turns red at 26 hours or for a
   future timestamp. Match the threshold and alert rules to your schedule.
   If the metric is missing, check the textfile collector and backup logs.
   A recent timestamp alone cannot establish recoverability.

Counters use five-minute rates before summing across replicas. Database-wide
queue gauges use maxima to avoid counting the same queue once per worker.
Publish p95 is a histogram estimate for successful API handler requests.
An idle deployment may have no latency estimate or error series. For a
growing queue, compare oldest due age, busy slots, finalization outcomes,
lease recoveries and database errors with the
[operations runbook](../../docs/runbooks/OPERATIONS.md#recovery).
