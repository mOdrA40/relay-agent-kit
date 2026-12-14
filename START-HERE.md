# Prompt pack

## Kickoff (paste into coding agent)

> You are the implementation agent for Relay. Read AGENTS.md, PLAN.md, PROGRESS.md and the relevant docs. Use $relay-implementation, $relay-go-engineering and $relay-verification. Implement M0 only. Inspect the environment and existing files first; verify supported Go and PostgreSQL versions and exact dependency compatibility using official upstream docs. Choose a local module path `relay.local/relay` unless an existing repo specifies one. Create the Go scaffold, tool pins, CI and baseline Compose/Makefile; do not implement delivery behavior yet. Run all available M0 checks, fix problems, report evidence and blockers in PROGRESS.md. Do not commit, push, deploy, or change accepted architecture without approval. Stop at the milestone gate.

## Continue (after review)

> Read AGENTS.md and PROGRESS.md, verify previous gate evidence against the current tree, and implement the next incomplete milestone only. Load relevant skills. Write tests for every acceptance criterion and run applicable checks. Preserve existing user work. If a previous gate is blocked, resolve it first or report the blocker rather than skipping ahead. Update PROGRESS.md with command output summaries and unresolved risks. Stop after the milestone.

## Independent review

> Act as a reviewer, not an implementer. Read AGENTS.md, architecture, contracts and PROGRESS.md, then review the current diff. Use $relay-postgres-reliability, $relay-webhook-security and $relay-verification when applicable. Prioritize correctness, crash windows, tenant leakage, SSRF, secret exposure, stale writes, retry exhaustion, migration safety and missing evidence. Findings first with severity, file/line, reproducer and proposed fix; distinguish confirmed issues from hypotheses. Do not modify files unless asked.

## Fix a finding

> Fix only the confirmed finding and its root cause. Add a regression test that fails before the fix, then run the relevant gate. Keep API compatibility and scope; document any unavoidable design deviation and request approval before proceeding with it.
