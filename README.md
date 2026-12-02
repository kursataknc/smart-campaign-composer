# Smart Campaign Composer

Turns a marketer's natural-language brief into an audience segment plus SMS and email copy using Claude, asks a human to approve, sends through a rate-limited queue to a mock provider, and shows live delivery status.

> Status: Phases 1-3 done (schema, migrations, seed, mock provider, segment DSL and compiler). LLM, content, queue, API and frontend are later phases.

## Architecture (so far)
- `backend/migrations/`: plain SQL, embedded in the binary and applied by `store.Migrate` (ordered, one transaction per file, advisory-locked).
- `backend/internal/seeddata`: pure, deterministic fake data generator (`Generate(Config{Users, Seed, Now})`).
- `backend/internal/store`: migration runner and `SeedAll` (truncate + `CopyFrom`, repeatable).
- `backend/cmd/seed`: migrates, then seeds; `docker compose up` runs it as a one-shot `seed` service.
- `backend/internal/provider`: the `Sender` interface (`Send(ctx, Message) (Result, error)`), classified errors (`KindTransient`, `KindRateLimited`, `KindPermanent`), a real `HTTPSender` and an in-process `Fake`; one contract suite runs against both.
- `backend/internal/provider/mockserver` and `backend/cmd/mockprovider`: the fake SMS/email provider. It injects 429 with `Retry-After`, 5xx and slow responses from a seeded, order-independent draw, and replays the first result for a repeated `Idempotency-Key`. See [ADR-0003](docs/adr/0003-mock-provider-and-idempotency.md).
- `backend/internal/segment`: the segment DSL. `Parse` (size, nesting and duplicate/unknown-key limits) -> `Validate` (one allowlist table of fields, operators, relations, enums; depth, node and value limits) -> `Compile(node, channel, clock)` to `{SQL, Args}`: fixed text plus `$n` only, with the channel consent filter always wrapped around the whole tree. `JSONSchema()` generates the closed schema the Phase 4 LLM tool will use. See [ADR-0004](docs/adr/0004-segment-dsl-and-compiler.md).
- `backend/internal/clock`: `Clock` interface with real and fake implementations; `within_days` windows read `now` from it.

## Data model
`users` and per-channel `channel_consents` (sms/email, granted/revoked), `orders`, `cart_events`; `campaigns` with revisioned `campaign_contents` and `llm_calls`; `messages` (the Postgres-backed queue, `UNIQUE(campaign_id, user_id, channel)` plus a unique idempotency key) and `message_attempts`. Details in [ADR-0002](docs/adr/0002-schema-and-seed.md).

## Mock provider
`docker compose up mockprovider` serves on `127.0.0.1:9090` (`POST /v1/sms`, `POST /v1/email`, `GET /healthz`, `GET /stats`). Every send needs an `Idempotency-Key`:
```sh
curl -si -XPOST localhost:9090/v1/sms -H 'Idempotency-Key: demo-1' -d '{"to":"+905551112233","body":"hi"}'
curl -s localhost:9090/stats    # unique accepted sends, replays, injected faults
```
Run it twice with the same key and the second answer carries `Idempotent-Replay: true` with the same `message_id`. Fault behavior is tuned by `MOCK_SEED`, `MOCK_RATE_LIMIT_RATE`, `MOCK_SERVER_ERROR_RATE`, `MOCK_DELAY_RATE`, `MOCK_DELAY_MS` and `MOCK_RETRY_AFTER_SECONDS` (see `.env.example`); the same seed gives the same faults for the same keys and attempts.

## Not built yet
LLM integration, content generation, queue/dispatcher, HTTP API, frontend.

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
