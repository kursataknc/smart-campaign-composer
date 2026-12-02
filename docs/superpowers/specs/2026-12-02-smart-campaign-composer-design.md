# Smart Campaign Composer: Design

Status: draft for owner approval (2026-12-02). Source brief: `docs/CASE.md`. Stack rationale: `docs/adr/0001-stack-and-queue.md`.

## Intent
Owner applies for an AI Native Software Engineer role. The case is graded on LLM integration (25), architecture and decisions (20), backend reliability (20), frontend (20), tests and code quality (15). Reviewers read the process as evidence: how the problem was approached and how AI output was verified. Success: a small, sound core flow that a reviewer can run with one command and the owner can defend line by line in a 30-minute review.

## Goals
- Brief to audience to copy to approval to queued send to live dashboard, end to end.
- LLM output is treated as untrusted input: structured, validated, repaired once, or rejected visibly.
- No duplicate sends, no sends without consent, rate limit of 100 msg/s per channel, crash-safe retries.
- `docker compose up` runs everything (seed, mock provider); `make test` runs with no API key.

## Non-goals
Scheduling, A/B variants, multi-language content, CI are bonus and cut first. No horizontal scaling of the dispatcher. No real SMS/email. No auth or multi-tenancy.

## Anti-goals (failure even if it "works")
LLM text reaching SQL; silent truncation of content; tests that need the network or an API key; mocked database hiding queue bugs; code the owner cannot explain.

## Approaches considered
Queue: Postgres `SKIP LOCKED` (chosen), Redis/asynq, in-memory channels. Language: Go (chosen) vs PHP/Laravel. Full reasoning in ADR-0001. Segment output: raw SQL from the LLM (rejected, unsafe) vs JSON DSL with allowlist validator compiled to parameterized SQL (chosen by owner).

## Architecture
Processes: `server` (HTTP API, SSE, worker; role selectable by flag), `mockprovider`, `seed`, Vue 3 SPA behind nginx. Postgres is the only stateful component.

External dependencies behind interfaces, each with real and fake implementations: `llm.Client`, `provider.Sender`, `clock.Clock`. The database is concrete and tested against real Postgres.

### Request flow
1. `POST /campaigns {brief}` creates a draft.
2. LLM call 1 (forced tool use) returns a segment DSL. Backend validates (allowlist of fields, operators, relations; depth and node limits; unknown keys are errors), compiles to parameterized SQL with the consent filter always injected, and returns the audience count. Invalid output gets one repair attempt (validation errors fed back), then a visible error.
3. LLM call 2 returns SMS body and email subject/body as JSON, streamed over SSE as preview. Only the final validated event enables approval. Limits: SMS <= 160 runes, email subject <= 80, checked worst-case (longest first name in the segment) and again after per-recipient rendering. Unknown `{{variables}}` are rejected.
4. Human edits (stored as a new `campaign_contents` revision with `source=human_edit`, revalidated) and approves.
5. Approval enqueues `messages` rows with rendered content in one transaction (`ON CONFLICT DO NOTHING` on the unique key makes re-approval idempotent).
6. Dispatcher per channel claims rows with `FOR UPDATE SKIP LOCKED` under a lease, takes tokens from a 100/s bucket, re-checks consent, calls `Sender` with an idempotency key, records a `message_attempts` row.
7. Dashboard follows status over SSE; `/metrics` and `/healthz` expose counters and liveness.

### Segment DSL
JSON tree of `and`/`or`/`not`, field predicates (`city`, `language`, ...) and relation predicates `exists`/`not_exists` over allowlisted relations (`orders`, `cart_events`) with relative windows (`within_days`). "Added to cart but did not buy in 30 days" is `exists(cart_events, added, within 30d) AND not_exists(orders, within 30d)`; this simplification is documented. Identifiers come from a fixed table; values are only bound parameters. `now()` comes from `clock.Clock`. `within_days = N` is the window `[now - N*24h, now]`, inclusive at both ends (ADR-0004); "did not buy" means no order in that same window, not "no order after the cart event".

### Retry and delivery
Exponential backoff with jitter; 429 honors `Retry-After`; 5xx and timeouts retry; 4xx (non-429) fail permanently; max attempts configurable (default 5) then `failed`. Expired leases are reclaimed after a crash. Provider idempotency key = hash(campaign, user, channel), so a retry after an ambiguous timeout cannot double-send at the provider.

### Data model
As in the approved plan: `users`, `channel_consents`, `orders`, `cart_events`, `campaigns`, `campaign_contents` (revisioned), `llm_calls` (raw output, validation errors, repair flag: audit and eval source), `messages` (`UNIQUE(campaign_id,user_id,channel)`, partial index on queued by channel/time), `message_attempts`. Migrations are plain SQL files.

## Testing
Real Postgres via compose for `make test`. Table tests plus an injection corpus for the segment validator/compiler. LLM eval set of recorded fixtures (malformed JSON, over-limit copy, unknown field, prompt-injection brief). Queue tests: double approval, crash and lease recovery, 429 handling, measured rate ceiling. API integration tests with fakes; vitest component tests for the SPA.

## Decisions left to the builder
Exact Go libraries (router, pgx, migration runner, metrics), SSE event shapes, UI layout and styling, seed value distributions (must make the sample brief return a non-trivial audience), mock provider failure rates (configurable via env, deterministic under a seed).

## Known limitations to state in README
Single dispatcher process; SMS counted in runes (real GSM-7/UCS-2 segmentation not modeled); no cross-campaign content dedupe; consent changes after approval are honored at send time.
