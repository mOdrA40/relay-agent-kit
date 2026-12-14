---
name: relay-verification
description: Verify Relay code changes and milestone gates through formatting, generation drift, lint, unit/race, PostgreSQL
  integration, fault injection, security regression, and reproducible benchmarking. Use before reporting any task complete
  or reviewing a change.
---

# Evidence-driven verification

Read relevant acceptance criteria in PLAN.md and docs/TESTING.md. Map each requirement to a test or manual reproducible check. Inspect diff and git status; ensure no unrelated or user edits removed.

1. Run pinned generation and drift check, format, vet/lint, unit/race and build (`make check` when available). Run integration against real PostgreSQL; require Docker in CI and report BLOCKED if required locally but unavailable. Run concurrency/fault cases with bounded synchronization, not sleeps alone. Check migrations and schema drift when relevant.
2. Test negative cases: bad input, foreign tenants, repeated keys, rollback/ambiguous commit, stale fencing, expired leases, replay race, disabled endpoints, SSRF and log redaction. A successful happy path is not proof of reliability. Do not change assertions simply to make failing tests pass.
3. Run govulncheck and inspect reachable findings. No external traffic; test fixtures must be isolated. For performance M7, record hardware/config, profile and actual raw summaries; distinguish test transport from production HTTPS. Never substitute guessed numbers.
4. Record exact commands/exit status, counts where available, failing cases, missing tools and artifacts in PROGRESS.md. Review git diff and classify critical/high findings first. Required gate cannot be marked complete if skipped or failed.

## Completion rubric
PASS = all applicable acceptance tests observed green; BLOCKED = environment/tool or unresolved dependency prevents required evidence; FAIL = reproduced defect. Report N/A with justification for genuinely inapplicable tests. Separate current observations from assumptions.
