# Smart Campaign Composer

Turns a marketer's natural-language brief into an audience segment plus SMS and email copy using Claude, asks a human to approve, sends through a rate-limited queue to a mock provider, and shows live delivery status.

> Status: Phase 1 done (schema, migrations, seed). Segment DSL, LLM, queue, API and frontend are later phases.

## Architecture (so far)
- `backend/migrations/`: plain SQL, embedded in the binary and applied by `store.Migrate` (ordered, one transaction per file, advisory-locked).
- `backend/internal/seeddata`: pure, deterministic fake data generator (`Generate(Config{Users, Seed, Now})`).
- `backend/internal/store`: migration runner and `SeedAll` (truncate + `CopyFrom`, repeatable).
- `backend/cmd/seed`: migrates, then seeds; `docker compose up` runs it as a one-shot `seed` service.

## Data model
`users` and per-channel `channel_consents` (sms/email, granted/revoked), `orders`, `cart_events`; `campaigns` with revisioned `campaign_contents` and `llm_calls`; `messages` (the Postgres-backed queue, `UNIQUE(campaign_id, user_id, channel)` plus a unique idempotency key) and `message_attempts`. Details in [ADR-0002](docs/adr/0002-schema-and-seed.md).

## Not built yet
Segment DSL and compiler, LLM integration, content generation, queue/dispatcher, mock provider, HTTP API, frontend.

## Quick start (target)
```sh
cp .env.example .env     # leave ANTHROPIC_API_KEY empty to use the mock LLM
docker compose up --build
make test            # backend tests use a throwaway Postgres (compose profile `test`)
make seed            # reseed the dev database
```

## Docs
- [DECISIONS.md](DECISIONS.md): key decisions and reasons
- [docs/adr/](docs/adr/): full decision records
- [docs/CASE.md](docs/CASE.md): the case brief
- [ai-sessions/](ai-sessions/): scrubbed Claude session exports and an index of how AI output was verified
