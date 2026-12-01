# Decisions

Short index of significant decisions and why. Each links to a full ADR in `docs/adr/`.

| # | Decision | Why (one line) | ADR |
|---|---|---|---|
| 1 | Go backend, Postgres as data store and queue (`SKIP LOCKED`), Vue 3 frontend | Reliability guarantees (dedupe, recovery) live in one transactional store; concurrency is explicit in Go | [0001](docs/adr/0001-stack-and-queue.md) |
| 2 | Separate per-channel consent table; `messages` doubles as queue; hand-written migration runner; pure seeded data generator | Delivery guarantees become DB constraints; reproducible seed gives the sample brief a real audience | [0002](docs/adr/0002-schema-and-seed.md) |
| 3 | Seeding is skip-if-populated by default; wiping requires `SEED_FORCE=1` (`make seed`) | `docker compose up` must never destroy campaigns or messages | [0002](docs/adr/0002-schema-and-seed.md) |

_Entries are added as each phase lands._
