# Decisions

Short index of significant decisions and why. Each links to a full ADR in `docs/adr/`.

| # | Decision | Why (one line) | ADR |
|---|---|---|---|
| 1 | Go backend, Postgres as data store and queue (`SKIP LOCKED`), Vue 3 frontend | Reliability guarantees (dedupe, recovery) live in one transactional store; concurrency is explicit in Go | [0001](docs/adr/0001-stack-and-queue.md) |
| 2 | Separate per-channel consent table; `messages` doubles as queue; hand-written migration runner; pure seeded data generator | Delivery guarantees become DB constraints; reproducible seed gives the sample brief a real audience | [0002](docs/adr/0002-schema-and-seed.md) |
| 3 | Seeding is skip-if-populated by default; wiping requires `SEED_FORCE=1` (`make seed`) | `docker compose up` must never destroy campaigns or messages | [0002](docs/adr/0002-schema-and-seed.md) |
| 4 | Mock provider with seeded, order-independent faults; accepted sends are recorded before a delay so a timed-out retry replays instead of resending; `Sender` errors map the retry policy; timeouts classified by `ctx.Err()`; `Retry-After` clamped to 5 min | Retries after an ambiguous timeout must never double-send, and fault runs must be reproducible | [0003](docs/adr/0003-mock-provider-and-idempotency.md) |
| 5 | Segment rules are a closed JSON DSL validated against one allowlist table and compiled to parameterized SQL; the compiler always wraps the tree in the channel consent filter; windows are `[now-N*24h, now]` from an injected clock; strings match exactly | LLM text must never reach SQL and consent must not depend on the model; exact boundaries need an injectable clock | [0004](docs/adr/0004-segment-dsl-and-compiler.md) |
| 6 | One-method `llm.Model` transport with all policy in `llm.Service`; tool use with `auto` tool choice by default (forced is opt-in); no temperature; catalog check instead of fuzzy city matching; stored rule is `Marshal(Parse(x))`; one repair call, `max_tokens`/refusal terminal; content limits in runes, worst-case then post-render, never truncated; every call audited, a recorder failure fails the call | Model output is untrusted and the fake and real client must not disagree about policy; the default model rejects forced tool choice and the API rejects sampling parameters | [0005](docs/adr/0005-llm-layer.md) |

_Entries are added as each phase lands._
