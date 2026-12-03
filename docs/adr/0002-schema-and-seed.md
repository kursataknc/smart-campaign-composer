# ADR-0002: Schema, migration runner and seed data

Status: accepted (2026-12-02)

## Context
Phase 1 needs a data model that makes the delivery guarantees (no duplicate sends, consent respected, restart-safe queue) database-enforced, plus a fake dataset big enough (~5000 users) that the sample brief ("Istanbul, added to cart in the last 30 days, no order, SMS consent") selects a real audience.

## Decision
- **Consent in its own table** (`channel_consents`, PK `(user_id, channel)`). A user can grant SMS and revoke email independently; the compiler adds the consent join, never the LLM. Revoked rows exist for each channel in the seed so filtering is testable.
- **`messages` is the queue.** One row per `(campaign, user, channel)` with `UNIQUE(campaign_id, user_id, channel)` and a unique `idempotency_key`. A partial index on `(channel, next_attempt_at) WHERE status = 'queued'` serves the dispatcher scan. All key columns are `NOT NULL`, otherwise NULLs would defeat the unique constraint.
- **Revisioned `campaign_contents`** (`UNIQUE(campaign_id, channel, revision)`, `source` = `llm` or `human_edit`): human edits never overwrite what the model produced, so the audit trail stays intact.
- **`llm_calls` keeps raw responses** and validation errors for every model call, so DSL rejections can be inspected later.
- **Hand-written migration runner** (`store.Migrate`, ~80 lines): embedded `NNNN_name.sql`, one transaction per file, `schema_migrations` bookkeeping, `pg_advisory_lock` against concurrent runners.
- **Seed generator is pure** (`seeddata.Generate(Config{Users, Seed, Now})`, seeded PCG, no wall clock) and separate from the DB writer (`store.SeedAll`, truncate + `CopyFrom` in one transaction). Distributions are pinned: Istanbul 30%, 70% SMS and 85% email consent, 25% without orders, 60% with cart events, about half of those with an order in the last 30 days. With 5000 users this yields roughly 150-250 matching users for the sample brief (tests assert >= 50). 3% of users get 20-30 rune first names and Turkish characters are common, so Phase 4 length-limit tests use realistic data.
- **Tests use a throwaway real Postgres** (`postgres-test` compose profile, tmpfs, one fresh database per test).
- **Images:** `golang:1.27-alpine` builder and `alpine:3.22` runtime exist and were used; one image builds every `cmd/*` binary.

## Alternatives rejected
- **goose / golang-migrate:** extra dependency for a handful of files; the runner is small enough to read in one sitting.
- **A `consent` column on `users`:** cannot express per-channel state or an `updated_at` per channel.
- **Separate `queue` table:** two sources of truth for message state; the `messages` row already carries everything the dispatcher needs.
- **Mocking the database in tests:** hides exactly the constraint and `SKIP LOCKED` behavior this project is meant to prove.
- **Seeding with `time.Now()` inside the generator:** makes datasets non-reproducible and tests flaky near time boundaries.

## Consequences
- Reseeding (`SeedAll`) wipes campaigns, messages and LLM calls too, so it is opt-in: `cmd/seed` runs `SeedIfEmpty` by default (a populated database is left alone, serialized by an advisory lock) and only `SEED_FORCE=1` (set by `make seed`) truncates and reloads. This keeps `docker compose up` safe once campaign data exists.
- Seed timestamps are relative to the run time, so the sample audience stays non-empty whenever you reseed.

## Updated (2026-12-03)
- The 150-250 figure was an estimate. With the finished seed the sample rule matches about 270 people (seed times are relative to the run, so the number moves). Tests still assert only >= 50.
- Compose now passes `SEED_FORCE` to the seed job. The job runs on every `up`, so the flag wipes each time while it stays set.
