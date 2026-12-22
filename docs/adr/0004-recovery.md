# ADR-0004 — Local observability and logical recovery

Accepted for M10 on 2026-12-22. Extends ADR-0002 and ADR-0003.

## Context

The previous restore test reused the source PostgreSQL cluster and its
roles. A service can look healthy while its delivery queue stalls or the
last usable backup is too old. The MVP uses one database and cannot
promise continuous availability or zero data loss.

## Decision

Keep private process metrics and use external Prometheus rules plus an
importable Grafana dashboard. Report archive creation via the node exporter
textfile collector. Use the start timestamp of the last successful dump
as a conservative freshness signal. Alert on missing data separately.
No automatic external notifications, new application listeners or runtime
monitoring dependencies.

Use PostgreSQL 18 custom-format logical dumps. Stream to OpenSSL CMS with
AES-256-GCM and a dedicated RSA recipient using OAEP. The backup writer
needs only the public recipient certificate. Protect the recovery private
key separately from both the archive and Relay master key. Record the
ciphertext digest in an independently trusted inventory. Anyone with the
public certificate can encrypt a replacement, so archive origin cannot
be established from the ciphertext or a colocated digest alone.

Restore only a trusted snapshot into an isolated, empty, pre-provisioned
database. Verify the digest and finish decryption in private scratch
storage before applying any SQL. Preserve ownership and ACLs. Recreate
logins separately with new passwords. Use transactional restore without
clean, overwrite, or down migrations. Reconcile pending and ambiguous
work and verify decryption before enabling dispatch.

## Trade-offs and limits

A snapshot excludes subsequent commits. Logical dumps omit cluster
globals, service configuration and WAL history. Restore needs scratch
capacity and time proportional to the data size. This profile assumes
Linux tools, trusted operators, a separate recovery inventory and a
restricted filesystem. Use a separate design review for point-in-time
recovery, standby promotion or multi-host failover.

The local drill has independent PostgreSQL cluster identifiers and data
directories but shares the laptop, temporary storage and test namespace.
It exercises process loss and reprovisioning. It cannot prove off-site
survival, actual recovery objectives, or notification delivery.
