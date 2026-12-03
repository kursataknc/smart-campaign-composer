# ADR-0001: Go backend, Postgres as data store and queue

Status: accepted (2026-12-02)

## Context
The case allows Go or PHP and leaves database, queue and libraries open. 20% of the score is architecture and 20% backend reliability. Requirements that drive the choice: async queue, max 100 msg/s per channel, no duplicate sends, a retry strategy we design ourselves, crash recovery, live status via streaming.

## Decision
- **Go** for the backend. Concurrency, rate limiting and SSE are explicit in code and easy to defend in review; static types help verify AI-generated code.
- **Postgres** for data and for the queue (`FOR UPDATE SKIP LOCKED` on a `messages` table). Duplicate prevention is a database constraint: `UNIQUE(campaign_id, user_id, channel)`.
- **Vue 3 + Vite + TypeScript** frontend.
- One Go binary runs API and worker (flag-selectable); a separate `mockprovider` binary simulates the SMS/email provider.

## Alternatives rejected
- **PHP (Laravel):** faster to scaffold (queues, factories, rate limiter built in) but the framework makes most decisions, SSE under PHP-FPM is awkward, and fewer of our own decisions are visible.
- **Redis/asynq queue:** fast and familiar, but state would live in two places (Redis and Postgres), making idempotency and recovery harder to reason about, plus one more container.
- **In-memory Go channels:** queue is lost on crash; contradicts the reliability goal.
- **Mixed PHP API + Go mock provider:** two toolchains for no evaluated benefit.

## Consequences
- Throughput ceiling is lower than a dedicated broker. Acceptable at case scale; to be stated in DECISIONS.md.
- Rate limiter is an in-process token bucket, so exactly one dispatcher per channel is supported. Horizontal scaling would need a shared budget (documented limitation).
- Queue behavior must be tested against real Postgres, not mocks.

## Updated (2026-12-03)
- The throughput ceiling and the single-dispatcher limit are stated in the README ("Known limits") and [ADR-0007](0007-queue-and-dispatch.md); the worker role is selected with `SERVER_ROLE` / `-role`.
