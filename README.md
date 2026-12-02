# Smart Campaign Composer

Turns a marketer's natural-language brief into an audience segment plus SMS and email copy using Claude, asks a human to approve, sends through a rate-limited queue to a mock provider, and shows live delivery status.

> Status: Phases 1-7 done (schema, migrations, seed, mock provider, segment DSL and compiler, LLM layer, campaign API with approval into the queue table, queue and dispatcher with rate limit, retry, recovery, `/metrics` and live status over SSE, and the Vue frontend behind an nginx proxy).

## Architecture (so far)
- `backend/migrations/`: plain SQL, embedded in the binary and applied by `store.Migrate` (ordered, one transaction per file, advisory-locked).
- `backend/internal/seeddata`: pure, deterministic fake data generator (`Generate(Config{Users, Seed, Now})`).
- `backend/internal/store`: migration runner and `SeedAll` (truncate + `CopyFrom`, repeatable).
- `backend/cmd/seed`: migrates, then seeds; `docker compose up` runs it as a one-shot `seed` service.
- `backend/internal/provider`: the `Sender` interface (`Send(ctx, Message) (Result, error)`), classified errors (`KindTransient`, `KindRateLimited`, `KindPermanent`), a real `HTTPSender` and an in-process `Fake`; one contract suite runs against both.
- `backend/internal/provider/mockserver` and `backend/cmd/mockprovider`: the fake SMS/email provider. It injects 429 with `Retry-After`, 5xx and slow responses from a seeded, order-independent draw, and replays the first result for a repeated `Idempotency-Key`. See [ADR-0003](docs/adr/0003-mock-provider-and-idempotency.md).
- `backend/internal/segment`: the segment DSL. `Parse` (size, nesting and duplicate/unknown-key limits) -> `Validate` (one allowlist table of fields, operators, relations, enums; depth, node and value limits) -> `Compile(node, channel, clock)` to `{SQL, Args}`: fixed text plus `$n` only, with the channel consent filter always wrapped around the whole tree. `JSONSchema()` generates the closed schema the LLM tool uses; `Marshal` re-encodes the parsed tree (that, not model text, is what is stored); `CheckCatalog` rejects city/language/category values that do not exist in the data (so `İstanbul` is a visible error, not an empty audience). See [ADR-0004](docs/adr/0004-segment-dsl-and-compiler.md).
- `backend/internal/llm`: `Service` turns a brief into a validated segment rule (`Segment`) and into streamed SMS/email copy (`StreamContent`, previews then exactly one validated `final` event). Policy lives once in the service (JSON-quoted brief, parse/validate/catalog check, ONE repair call, `max_tokens` and refusal are terminal, every call audited in `llm_calls`); the transport is the one-method `Model` interface with a real `AnthropicModel`, a scripted `FakeModel` and a demo model for `LLM_MODE=mock` (default, no key needed). Eval fixtures are in `backend/testdata/llm`; a real-API check sits behind `-tags live` and never runs in `make test`. See [ADR-0005](docs/adr/0005-llm-layer.md).
- `backend/internal/content`: `{{first_name}}` templates, SMS <= 160 and subject <= 80 runes measured worst-case at validation and again after rendering; over limit is an error, never a truncation; `Validated` can only be built by `Validate`.
- `backend/internal/campaign`: the domain service. `Create` (draft, then one `llm.Segment` call, audience sizes per channel), `StreamContent` / `EditContent` (revisions, always revalidated), `Approve` (one transaction: row lock, content re-validated into a `content.Validated`, audience recomputed with the consent filter, per-recipient render, `ON CONFLICT DO NOTHING`), and the status state machine (`draft -> approved -> sending -> completed`). See [ADR-0006](docs/adr/0006-campaign-api.md).
- `backend/internal/api` and `backend/cmd/server`: stdlib `net/http` handlers (`POST /campaigns`, `GET /campaigns/{id}`, `POST /campaigns/{id}/content/stream` as SSE, `PUT /campaigns/{id}/content`, `POST /campaigns/{id}/approve`, `GET /healthz`). Strict JSON limits, one `{error:{code,message}}` format with a fixed message per code, no model text in responses or logs. No authentication (known limit).
- `backend/internal/queue`: every SQL statement that moves a message: `Claim` (one `FOR UPDATE SKIP LOCKED` statement under a lease, attempts bumped at claim), `Record` (fenced by status and attempt number, so a worker that lost its lease cannot overwrite the new owner), `Reap` (expired leases back to the queue or `failed`, recorded as ambiguous), `Release`, `Consent`, and `Sweep` (one idempotent statement that completes campaigns with no queued or sending message left, including empty ones). "Now" always comes from `clock.Clock`.
- `backend/internal/dispatch`: `Limiter` (burst-1 token bucket per channel), `decide` (the retry table), `Dispatcher` (`RunOnce` = claim, consent re-check, token, send, record; `Run` = workers per channel, lease reaper, completion sweep; shutdown waits for in-flight sends). See [ADR-0007](docs/adr/0007-queue-and-dispatch.md).
- `backend/internal/metrics`: Prometheus text derived from the database (plus limiter wait and stale drops from the local dispatcher). `GET /campaigns/{id}/events` in `internal/api` is the live status SSE.
- `frontend/`: Vue 3 + Vite + TypeScript + Pinia. `src/flow/machine.ts` is a pure state machine (one `canApprove` decides the Approve button); `src/sse/` is a fetch + ReadableStream SSE parser (the content stream is a POST); `src/stores/live.ts` wraps `EventSource` for the delivery panel; `src/lib/runes.ts` counts Unicode code points like the backend. nginx (`frontend/nginx/`) serves the build and proxies `/api/` to the server with SSE unbuffered, so the browser needs one origin and no CORS. See [ADR-0008](docs/adr/0008-frontend-proxy-and-flow.md).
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

## Campaign API (Phase 5)
With the stack up (`docker compose up --build`, mock LLM by default):
```sh
ID=$(curl -s -XPOST localhost:8080/campaigns -H 'Content-Type: application/json' \
  -d '{"brief":"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul kullanıcılarına %30 indirim hatırlatması gönder."}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["id"])')
curl -sN -XPOST localhost:8080/campaigns/$ID/content/stream     # SSE: preview..., final
curl -s  -XPOST localhost:8080/campaigns/$ID/approve -H 'Content-Type: application/json' -d '{"revision":1}'   # queues messages; a retry returns the same result
```
Errors are `{"error":{"code","message"}}`; an empty audience answers `409 empty_audience` unless the body also has `"allow_empty_audience":true`, and approving a revision that is no longer current answers `409 content_changed`.

## Sending (Phase 6)
`approve` queues messages; the worker sends them. `SERVER_ROLE=all` (default) runs API and worker in one process, `api` and `worker` split them (a worker serves only `/healthz` and `/metrics`).
```sh
curl -sN localhost:8080/campaigns/$ID/events     # SSE: {"status":"sending","total":428,"sms":{"queued":..,"sent":..},...}, closes at completed
curl -s  localhost:8080/metrics | grep composer_  # Prometheus text, derived from the database
curl -s  localhost:9090/stats                     # the mock's unique accepted sends equal the sent rows
```
- **Rate:** 100 msg/s per channel (`RATE_LIMIT_PER_SEC`), burst 1. Measured with 8 workers per channel on real Postgres: mean **100.0 msg/s** per channel, at most **101-102** sends in any one-second window over repeated runs (scheduler jitter: each send lags its slot by microseconds), **202-204** for SMS and email together. The strict one-second proof is the fake-clock test (exactly 100); the real-time test asserts only an upper bound (<= 105) and logs the numbers.
- **Retry:** transient/5xx/timeout back off exponentially with jitter, 429 honours `Retry-After` (capped at 5 min) and counts as an attempt, 4xx (422 included) fails at once, a malformed 2xx or our own timeout is retried with the same idempotency key and recorded as `ambiguous`; `MAX_ATTEMPTS` (5) total sends, then `failed`.
- **Recovery:** a claimed message is leased (`LEASE_SECONDS`); a crashed worker's rows return to the queue and the provider replays the idempotency key instead of sending twice. A campaign with nothing to send completes within a second; a campaign in which every recipient was skipped says so (`all_recipients_skipped`).
- **Known limits:** one dispatcher process (the rate limiter is in-process, two workers would each allow 100/s); delivery to the provider is exactly-once only through its idempotency key; a message that fails after an ambiguous attempt may have been delivered (`last_error` starts `ambiguous:`).

## Frontend (Phase 7)
`make up` (or `docker compose up --build`) then open http://localhost:8081 (`FRONTEND_PORT`). The default `LLM_MODE=mock` needs no key and shows a "Demo mode" badge. Flow: describe the campaign (English or Turkish) -> audience (size, per-channel reach, rule summary and raw rule) -> content streams in -> edit and approve -> live delivery. A page can be reopened at `/c/<id>`; the last campaign id is remembered in this browser.
```sh
cd frontend && npm install && npm run dev   # dev server on :5173, proxies /api to 127.0.0.1:8080 (docker compose up server)
make test-frontend                           # vitest: parser, runes, error mapping, stores, every screen state (no key, no network)
make test-proxy                              # builds the real nginx image behind a fake slow SSE upstream
make e2e                                     # the whole flow through the proxy with curl (stack must be up)
```
Screens (dark theme shown; light follows the OS):

| Brief | Audience |
|---|---|
| ![brief](docs/screenshots/01-brief.png) | ![audience](docs/screenshots/02-audience.png) |
| **Review and approve** | **Over the limit (counter, variable warning)** |
| ![review](docs/screenshots/03-review.png) | ![over limit](docs/screenshots/05-over-limit.png) |

![delivery](docs/screenshots/04-delivery-completed.png)

A short recording of the whole flow: [docs/screenshots/demo.mp4](docs/screenshots/demo.mp4).

- **Characters** are Unicode code points (`Array.from`), the same as the backend's rune count: `😀` is 1, `İ` and composed `ş` are 1, their decomposed forms (NFD) are 2. A shared fixture (`backend/testdata/runes.json`) is read by a Go test and by vitest. SMS <= 160 and subject <= 80, measured after `{{first_name}}` is filled in; the counter counts it as 10 (its fallback), the server has the last word and its message is shown inline.
- **Safety:** no `v-html` anywhere (a test scans the source), CSP `default-src 'self'`, Approve only ever sends the stored revision, a stale revision shows "content changed" with Reload.
- **Known limits** (details in ADR-0008): no campaign list (only the last id is remembered), a refresh during content streaming loses the stream, the first-name length is estimated, no authentication.
- **Next step:** expose `max_first_name_runes` (the longest first name in the audience) in the segment response so the counter can be exact instead of an estimate.

## Not built yet
Authentication, a campaign list.

## LLM configuration
`LLM_MODE` (`mock` default | `anthropic`), `ANTHROPIC_API_KEY` (only read from the environment), `LLM_MODEL` (`claude-sonnet-5-5`), `LLM_MAX_TOKENS` (8192), `LLM_EFFORT` (`medium`), `LLM_TOOL_CHOICE` (`auto` | `forced`), `LLM_TIMEOUT_SECONDS` (60). There is no temperature setting; see ADR-0005. Manual real-API check: `ANTHROPIC_API_KEY=... go test -tags live -run Live -v ./internal/llm` from `backend/`.

## Quick start (target)
```sh
cp .env.example .env     # leave ANTHROPIC_API_KEY empty to use the mock LLM
docker compose up --build        # UI on http://localhost:8081, API on 127.0.0.1:8080
make test            # scripts, backend (throwaway Postgres, compose profile `test`) and frontend tests
make seed            # reseed the dev database
```

## Docs
- [DECISIONS.md](DECISIONS.md): key decisions and reasons
- [docs/adr/](docs/adr/): full decision records
- [docs/CASE.md](docs/CASE.md): the case brief
- [ai-sessions/](ai-sessions/): scrubbed Claude session exports and an index of how AI output was verified
