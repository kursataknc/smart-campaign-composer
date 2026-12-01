# Decisions

Short index of significant decisions and why. Each links to a full ADR in `docs/adr/`.

| # | Decision | Why (one line) | ADR |
|---|---|---|---|
| 1 | Go backend, Postgres as data store and queue (`SKIP LOCKED`), Vue 3 frontend | Reliability guarantees (dedupe, recovery) live in one transactional store; concurrency is explicit in Go | [0001](docs/adr/0001-stack-and-queue.md) |

_Entries are added as each phase lands._
