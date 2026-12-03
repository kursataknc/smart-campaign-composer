# Decisions

One line per decision; each links to the full record (context, decision, rejected alternatives). Records are not rewritten: later changes are noted in them as "Updated".

| ADR | Decision | Why |
|---|---|---|
| [0001](docs/adr/0001-stack-and-queue.md) | Go backend; Postgres is both the database and the queue; Vue 3 frontend | Delivery guarantees live in one transactional store; the price is a lower throughput ceiling than a broker, accepted at this scale |
| [0002](docs/adr/0002-schema-and-seed.md) | Per-channel consent table; `messages` is the queue; small own migration runner; deterministic seed | Guarantees become database constraints; the sample brief has a real audience |
| [0002](docs/adr/0002-schema-and-seed.md) | Seeding skips a populated database; wiping needs `SEED_FORCE=1` | `docker compose up` must never destroy campaigns |
| [0003](docs/adr/0003-mock-provider-and-idempotency.md) | Mock provider with seeded faults and idempotent replay; typed error kinds; redirects never followed | A retry after an ambiguous timeout must not send twice, and fault runs must repeat |
| [0004](docs/adr/0004-segment-dsl-and-compiler.md) | Segment rules are a closed JSON DSL, validated against one allowlist and compiled to parameterized SQL; consent is added by the compiler | Model text never reaches SQL and consent never depends on the model |
| [0005](docs/adr/0005-llm-layer.md) | One-method model transport with all policy above it; one repair call; truncation and refusal are final; limits never truncate; every call audited | Model output is untrusted, and the fake and real client cannot disagree about policy |
| [0006](docs/adr/0006-campaign-api.md) | Approval is one transaction on a named revision that re-validates the text and recomputes the audience | A second approval creates nothing, and only text a human saw is sent |
| [0007](docs/adr/0007-queue-and-dispatch.md) | `SKIP LOCKED` claims under leases, fenced results, burst-1 limiter per channel, pure retry table, idempotent completion sweep, database-derived metrics; one dispatcher process | Crashes must not lose or duplicate, and 100/s must be provable with a fake clock |
| [0008](docs/adr/0008-frontend-proxy-and-flow.md) | nginx serves the UI and proxies `/api/` (no CORS), re-resolving the server; code-point counting shared with Go; a pure flow state machine; Playwright left out | One origin, one meaning for a limit, and Approve only sends what was seen |

Delivery choices without an ADR of their own: host ports are configurable, `make test` is uncached and race-checked, and CI runs the same checks with no secrets ([Phase 8 plan](docs/superpowers/plans/2026-12-03-phase-8-delivery.md)). No licence file: the code is a case study, all rights reserved.
