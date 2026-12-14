---
name: relay-implementation
description: Plan and implement one Relay milestone or feature slice, coordinate scoped coding work, review architecture decisions,
  and record truthful completion evidence. Use before nontrivial implementation, when continuing a milestone, or when resolving
  scope and acceptance criteria.
---

# Implement one vertical slice

1. Read root AGENTS.md, PLAN.md and PROGRESS.md; inspect working tree and current code. Verify last gate evidence still applies. Select next unblocked milestone unless user requests a narrower task.
2. Read only the relevant architecture, API, data model or security docs. Identify invariants, likely failure windows, affected files, acceptance tests and dependencies. If contract conflicts, stop at the conflicting boundary, explain options and seek approval; do not silently rewrite architecture.
3. Choose minimal implementation. Route domain work to appropriate skills using AGENTS.md. If parallel agents are available, split only disjoint areas and define interfaces first; orchestrator owns integration and reviews all changes. Do not assume availability.
4. Implement in testable increments. Avoid speculative abstractions, needless refactors, broad upgrades and unrelated changes. Never expose real credentials or send external webhooks during development.
5. Use relay-verification before completion. Update documentation and PROGRESS.md with actual commands, status, blocked tests and next action. Stop at milestone gate.

## Output
Report task ID, changes, decisions, test evidence, skipped checks, unresolved risks and next step. Treat a blocked required gate as BLOCKED, not DONE. Avoid claiming production readiness without M7 evidence.
