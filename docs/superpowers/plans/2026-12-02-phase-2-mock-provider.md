# Phase 2: Mock Provider Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A `mockprovider` HTTP binary that simulates an SMS/email provider (seeded 5xx, 429 + `Retry-After`, slow responses, `Idempotency-Key` replay), plus `internal/provider` with a `Sender` interface, a real HTTP client and a fake, all proven by one shared contract test.

**Architecture:** `provider.Sender` is the only seam the future dispatcher (Phase 6) sees. `HTTPSender` talks to the mock over HTTP; `Fake` is the in-process double for unit tests. Fault injection is a pure function of `(seed, idempotency key, attempt number)`, so the same retries produce the same faults regardless of request interleaving. The mock records an accepted send before it can be delayed, so an ambiguous timeout followed by a retry with the same key never produces a second send.

**Tech Stack:** Go 1.27 stdlib only (`net/http`, `httptest`, `crypto/sha256`); no new dependencies. Docker compose for the service.

**Spec:** `docs/superpowers/specs/2026-12-02-smart-campaign-composer-design.md` ("Retry and delivery", "Request flow" step 6, "Testing"). Rules: `CLAUDE.md`. Earlier decisions: ADR-0001, ADR-0002.

## Global Constraints
- Go module `smartcampaign` under `backend/`; stdlib only in this phase.
- English code, comments, commits. Conventional Commits, scopes `provider`, `docker`, `docs`; body explains why and references ADR-0003; message ends with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. Commit messages are passed from a file in the scratchpad (`git commit -F <file>`), never `-F -`. Stage explicit paths, no `git add -A`. No push.
- Run `make scrub-sessions` and the relevant tests with `-count=1` before every commit; a `(cached)` result is not evidence.
- Hard rule 2: no test needs `ANTHROPIC_API_KEY` or external network. Loopback `httptest` servers are allowed; nothing else.
- Hard rule 5: every send carries an `Idempotency-Key`; an empty key is rejected client-side (never sent) and server-side (400).
- Channels are exactly `sms` and `email`. The provider never truncates or rewrites content (hard rule 4); length limits belong to Phase 4.
- Failure classes (spec "Retry and delivery"): 429 honors `Retry-After`; 5xx and timeouts retry; other 4xx fail permanently.
- Time is not read inside logic: the mock server sleeps through an injected `Sleep func(ctx context.Context, d time.Duration) error` (no `clock` package yet; Phase 6 introduces it, and because `Sleep` is injected this does not break hard rule 2).
- `Retry-After` is parsed as integer seconds and clamped to `provider.MaxRetryAfter = 5 * time.Minute` before it is converted to a `time.Duration`.
- Queue, dispatcher and the 100 msg/s limiter are Phase 6, not here. The mock does not enforce a global rate; its 429s are injected faults.
- Idempotency store is in memory and unbounded (acceptable for a mock; stated in ADR-0003).

## Review Focus
1. **Ambiguous timeout:** the mock accepts and records a send, then delays the response past the client timeout; the retry with the same key gets the first result and the provider's accepted count stays 1 (Tasks 3, 4b).
2. **Missing or empty `Idempotency-Key`:** never leaves the client, and the server answers 400 instead of sending unkeyed (Tasks 1, 3, 4a).
3. **Same key, different payload:** 422, not a silent replay of a different message (Task 3).
4. **Concurrent first requests with the same key:** exactly one accepted, the rest replay (Task 3, run with `-race`).
5. **Hostile `Retry-After`** on a 429 (missing, negative, non-numeric, `99999999999`, `9223372036854775807`, `9223372036854775808`): the client reports `RateLimited` with `RetryAfter` of 0 (unusable) or at most 5 minutes, never a negative or multi-year duration from overflow (Task 4a).

---

### Task 1: Provider contract: types, errors, `Sender`, `Fake`

**Files:**
- Create: `backend/internal/provider/provider.go`, `backend/internal/provider/errors.go`, `backend/internal/provider/fake.go`, `backend/internal/provider/provider_test.go`, `backend/internal/provider/fake_test.go`

**Interfaces:**
- Produces:
  - `type Channel string`; consts `ChannelSMS Channel = "sms"`, `ChannelEmail Channel = "email"`.
  - `type Message struct{ Channel Channel; To, Subject, Body, IdempotencyKey string }` (`Subject` only for email).
  - `func (m Message) Validate() error`: rejects unknown channel, empty `To`, empty `Body`, empty `IdempotencyKey`, and non-empty `Subject` on sms (`errors.Is(err, ErrInvalidMessage)`; the missing-key case also satisfies `errors.Is(err, ErrMissingIdempotencyKey)`).
  - `type Result struct{ ProviderMessageID string; Replayed bool }`.
  - `type Sender interface{ Send(ctx context.Context, m Message) (Result, error) }`.
  - `type Kind int`; consts `KindTransient` (5xx, timeout, network), `KindRateLimited` (429), `KindPermanent` (other 4xx).
  - `type Error struct{ Kind Kind; Status int; RetryAfter time.Duration; Err error }` implementing `error` and `Unwrap`; `func AsError(err error) (*Error, bool)` (via `errors.As`).
  - `type Fake struct`, `func NewFake() *Fake`, `(*Fake).Send` (implements `Sender`), `(*Fake).Enqueue(errs ...error)` (next calls return these in order, `nil` entry means success), `(*Fake).Accepted() []Message` (unique by key, first-seen order), `(*Fake).Attempts() int` (every `Send` call that passed `Validate`).
  - Fake semantics: success ids are `fake-<n>` by acceptance order; a key already accepted returns the first `Result` with `Replayed: true`, does not consume the queue and does not add to `Accepted`; a scripted error does not record the message.

- [ ] **Step 1: Write failing tests** in `provider_test.go`: `TestMessageValidate` (table: valid sms, valid email with subject, empty key, unknown channel, empty `To`, empty body, sms with subject), `TestMessageValidate_missingKeyIsSentinel`, `TestAsError` (wrapped `*Error` found; plain error not). In `fake_test.go`: `TestFake_successAndReplay` (same key twice: one in `Accepted`, second `Replayed`, same id), `TestFake_scriptedErrorsInOrder` (`Enqueue(transientErr, nil)`: first call `Kind == KindTransient`, second succeeds, third succeeds), `TestFake_failedSendNotRecorded`, `TestFake_rejectsInvalidMessage`, `TestFake_concurrentSameKeyAcceptsOnce` (50 goroutines).
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/provider/ 2>&1 | tail -20`. Expected: FAIL (package does not compile).
- [ ] **Step 3: Implement** the types and `Fake` as specified. `Fake` guards state with one mutex; `Validate` is the single validation path reused by the HTTP client in Task 4a.
- [ ] **Step 4: Run** `cd backend && go test -race -count=1 ./internal/provider/ 2>&1 | tail -20`. Expected: `ok`.
- [ ] **Step 5: Commit** `feat(provider): add Sender interface, error classes and fake sender`.

### Task 2: Seeded fault decision

**Files:**
- Create: `backend/internal/provider/mockserver/faults.go`, `backend/internal/provider/mockserver/faults_test.go`

**Interfaces:**
- Produces:
  - `type Rates struct{ RateLimit, ServerError, Delay float64 }`; `func (r Rates) Validate() error` (each in [0,1], sum <= 1). It is the only place this rule lives. Failures return `*RatesError{Field string}` with `Field` one of `"rate_limit"`, `"server_error"`, `"delay"`, `"sum"` so callers can name the offending setting.
  - `type FaultKind int`; consts `FaultNone`, `FaultRateLimit`, `FaultServerError`, `FaultDelay`.
  - `type Fault struct{ Kind FaultKind; Status int }` (`Status` is 429, or one of 500/502/503 for server errors, else 0).
  - `func Decide(seed int64, rates Rates, key string, attempt int) Fault`: pure. Draw `u in [0,1)` from the first 8 bytes of `sha256(encode(seed, attempt, key))` where `encode` is unambiguous: `seed` as 8-byte big-endian, `attempt` as 8-byte big-endian, `len(key)` as 4-byte big-endian, then the key bytes (no separator characters). `encode` is an unexported `drawInput(seed int64, key string, attempt int) []byte`; bands in order: rate-limit `[0, RateLimit)`, server error next `ServerError` wide, delay next `Delay` wide, else none. The server-error status comes from other bytes of the same hash.

- [ ] **Step 1: Write failing tests**: `TestDecide_deterministic` (same inputs, same output, 100 repeats), `TestDecide_varyBySeedKeyAttempt` (over 200 keys at 50% error rate, changing seed or attempt changes at least one outcome), `TestDecide_zeroRatesNeverFault` (10 000 keys), `TestDecide_distributionMatchesRates` (10 000 keys, rates 0.10/0.15/0.05, each observed share within 2 points), `TestDecide_serverErrorStatuses` (only 500, 502, 503 appear and all three appear), `TestRatesValidate` (negative, above 1, sum 1.01 rejected with the matching `RatesError.Field`; sum exactly 1 accepted), `TestDrawInput_noCollisions` (distinct `(seed, key, attempt)` triples give distinct bytes, including `key="a|1", attempt=2` vs `key="a", attempt=...` style pairs and keys that are prefixes of each other).
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/provider/mockserver/ 2>&1 | tail -20`. Expected: FAIL.
- [ ] **Step 3: Implement** `Rates`, `Fault`, `Decide`.
- [ ] **Step 4: Run** same command. Expected: `ok`.
- [ ] **Step 5: Commit** `feat(provider): add seeded fault decision for the mock provider`.

### Task 3: Mock server handler and idempotency store

**Files:**
- Create: `backend/internal/provider/mockserver/server.go`, `backend/internal/provider/mockserver/server_test.go`

**Interfaces:**
- Consumes: `Rates`, `Decide`, `provider.Channel`.
- Produces:
  - `type Options struct{ Seed int64; Rates Rates; Delay time.Duration; RetryAfter time.Duration; Sleep func(ctx context.Context, d time.Duration) error }` (nil `Sleep` means real sleep; `RetryAfter` is rendered as whole seconds, minimum 1).
  - `func New(opts Options) *Server`; `(*Server).Handler() http.Handler`.
  - Routes: `POST /v1/sms` body `{"to","body"}`, `POST /v1/email` body `{"to","subject","body"}`, `GET /healthz` (200 `ok`), `GET /stats`.
  - Success: `200 {"message_id":"msg_<first 16 hex of sha256(key)>"}`; a replay returns the identical body plus header `Idempotent-Replay: true`.
  - Errors are JSON `{"error":"..."}`: missing/empty `Idempotency-Key`, malformed JSON, unknown fields, empty `to` or `body`, wrong method: 400/405; same key with a different payload fingerprint and an already accepted send: 422; injected 429 carries `Retry-After`; injected 5xx uses `Fault.Status`.
  - Key table entry: `{attempt int; accepted *send}` where `send{fingerprint, messageID}` exists only after a successful acceptance. Failed attempts (429, 5xx) only advance `attempt`; they do not pin a payload. Order per request: validate; under the mutex look up the key: an accepted send with equal fingerprint is a replay (skips fault injection), an accepted send with a different fingerprint is 422 (the 422 check applies to accepted sends only); otherwise `attempt++` and `Decide`. 429 and 5xx faults record no send. `FaultNone` and `FaultDelay` record the send inside the same critical section; `FaultDelay` then releases the mutex and calls `Sleep(ctx, Delay)` before responding. The mutex is never held across `Sleep` or any I/O.
  - `GET /stats` returns `{"accepted":{"sms":n,"email":n},"replays":n,"faults":{"rate_limit":n,"server_error":n,"delay":n}}`; `accepted` counts unique keys.

- [ ] **Step 1: Write failing tests** using `httptest.NewServer(New(opts).Handler())` and a recording `Sleep`:
  - `TestServer_acceptsSMSAndEmail`, `TestServer_requiresIdempotencyKey` (absent and empty: 400, stats accepted stays 0), `TestServer_rejectsBadPayloads` (malformed JSON, unknown field, empty body, empty `to`: 400), `TestServer_sameKeyReplays` (same id, `Idempotent-Replay: true`, accepted 1, replays 1), `TestServer_sameKeyDifferentPayloadIs422`.
  - `TestServer_rateLimitFaultHasRetryAfter` (rates `{RateLimit:1}`, `RetryAfter: 2s`: status 429, header `Retry-After: 2`, nothing recorded, same key retried against a server with rates zero would succeed: assert accepted is 0).
  - `TestServer_serverErrorFaultNotRecorded` (rates `{ServerError:1}`: 5xx, accepted 0).
  - `TestServer_delayFaultRecordsThenReplays` (rates `{Delay:1}`, `Delay: 3s`, recording `Sleep` captured `3s`; first call 200 and accepted 1; second call same key is a replay and `Sleep` is not called again). This is Review Focus 1 at the server level.
  - `TestServer_replayBypassesFaults` (`Rates{Delay:1}`: the first call draws a delay and `Sleep` runs once; the second call with the same key must not draw again, so `Sleep` has been called once in total).
  - `TestServer_deterministicFaultSequence` (two servers, same seed and rates, same ordered requests: identical status sequences; different seed differs somewhere over 200 requests).
  - `TestServer_concurrentSameKeyAcceptsOnce` (50 goroutines, same key and payload, rates zero: accepted 1, replays 49). Run with `-race`.
  - `TestServer_failedAttemptDoesNotPinPayload` (find a key whose attempt 1 draws a server error and attempt 2 draws none, using `Decide` from Task 2 in the test; send payload A, get 5xx, retry the same key with payload B: 200, not 422).
  - `TestServer_delayedRequestsDoNotSerialize` (`Rates{Delay:1}`, a `Sleep` that blocks on a barrier until 5 concurrent callers are inside it; 5 concurrent requests with distinct keys all complete. If `Sleep` ran under the mutex this deadlocks, so the test fails by timeout after 5 s with a clear message).
  - `TestServer_stats` (counts per channel and per fault kind).
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/provider/mockserver/ 2>&1 | tail -30`. Expected: FAIL.
- [ ] **Step 3: Implement** `Server` with one mutex around the key table (`map[string]entry{fingerprint, attempt, messageID}`) and counters. Fingerprint is `sha256(channel|to|subject|body)`. Decode with `DisallowUnknownFields`, body limited to 1 MiB.
- [ ] **Step 4: Run** `cd backend && go test -race -count=1 ./internal/provider/mockserver/ 2>&1 | tail -30`. Expected: `ok`.
- [ ] **Step 5: Commit** `feat(provider): add mock provider HTTP handler with idempotency replay`.

### Task 4a: Real HTTP client

**Files:**
- Create: `backend/internal/provider/http.go`, `backend/internal/provider/http_test.go`

**Interfaces:**
- Consumes: `provider.Message`, `Validate`, `Error`, the wire format from Task 3 (routes, `Idempotent-Replay` header, JSON `error` field).
- Produces: `func NewHTTPSender(baseURL string, timeout time.Duration) *HTTPSender` implementing `Sender`; `timeout` bounds each request including reading the body. `const MaxRetryAfter = 5 * time.Minute`.
  - `Message.Validate` runs first; a validation error returns before any network call.
  - Posts to `/v1/sms` or `/v1/email` with `Idempotency-Key` and `Content-Type: application/json`.
  - 2xx: `Result{ProviderMessageID, Replayed: header Idempotent-Replay == "true"}`.
  - 429: `*Error{Kind: KindRateLimited, Status: 429, RetryAfter}`. 5xx: `KindTransient`. Other 4xx (including 422): `KindPermanent`. The error text for non-2xx includes the JSON `error` field when present.
  - `Retry-After` parsing: `strconv.ParseInt(v, 10, 64)`; a parse error (including values above `MaxInt64`), negative or zero means `0`; otherwise clamp the seconds to `int64(MaxRetryAfter/time.Second)` (300) **before** multiplying by `time.Second`.
  - Transport failures are classified by `ctx.Err()`, not by `errors.Is(err, context.DeadlineExceeded)` (that is true for both the client timeout and a caller deadline): if `ctx.Err() != nil` return the context error unwrapped by `Error` (so `errors.Is(err, context.Canceled)` or `DeadlineExceeded` holds and `AsError` is false); otherwise it is a client timeout or network error and becomes `*Error{Kind: KindTransient}`.

- [ ] **Step 1: Write failing tests** (stub `httptest` servers, no mock): `TestHTTPSender_sendsKeyAndJSON` (path, headers, body; Turkish text `Merhaba İstanbul şğı` survives), `TestHTTPSender_missingKeyNeverHitsNetwork` (server request count 0; `errors.Is(err, ErrMissingIdempotencyKey)`), `TestHTTPSender_classifiesStatuses` (table: 500/502/503 transient, 429 rate-limited, 400/404/422 permanent), `TestHTTPSender_retryAfterParsing` (table: `"3"` is 3s; `""`, missing, `"-5"`, `"0"`, `"abc"`, `"9223372036854775808"` are 0; `"300"`, `"301"`, `"99999999999"`, `"9223372036854775807"` are all exactly 5 minutes; no result is negative), `TestHTTPSender_clientTimeoutIsTransient` (handler sleeps past a 50 ms client timeout, caller context has no deadline: `KindTransient`), `TestHTTPSender_callerDeadlineBeforeClientTimeoutIsContextError` (caller deadline 50 ms, client timeout 500 ms, slow handler: `errors.Is(err, context.DeadlineExceeded)`, `AsError` false), `TestHTTPSender_clientTimeoutBeforeCallerDeadlineIsTransient` (client timeout 50 ms, caller deadline 1 s: `AsError` true with `KindTransient`, and `ctx.Err()` is nil), `TestHTTPSender_callerCancelIsNotClassified` (`errors.Is(err, context.Canceled)`, `AsError` false), `TestHTTPSender_connectionRefusedIsTransient` (closed server URL).
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/provider/ 2>&1 | tail -30`. Expected: FAIL (`NewHTTPSender` undefined).
- [ ] **Step 3: Implement** `HTTPSender` (one shared `http.Client{Timeout}`; cap response body reads at 64 KiB).
- [ ] **Step 4: Run** `cd backend && go test -race -count=1 ./internal/provider/ 2>&1 | tail -30`. Expected: `ok`.
- [ ] **Step 5: Commit** `feat(provider): add HTTP sender with error classification`.

### Task 4b: Shared contract suite and mock integration tests

**Files:**
- Create: `backend/internal/provider/contract_test.go` (package `provider_test`; imports `mockserver`, which is why it is an external test package)

**Interfaces:**
- Consumes: `Fake`, `HTTPSender`, `mockserver.New`/`Options`/`Rates`.
- Produces: tests only.

- [ ] **Step 1: Write failing tests**: one function `runContract(t, newSender func(t *testing.T) provider.Sender)` executed as `TestContract_Fake` and `TestContract_HTTPAgainstMock` (HTTP against a zero-fault mock). Subtests: `accepts_sms_and_email`, `same_key_replays_same_result`, `empty_key_rejected`, `invalid_message_rejected`, `unicode_body_round_trips_without_error`. Then `TestHTTPAgainstMock_ambiguousTimeoutThenRetryIsOneSend` (mock `Rates{Delay:1}`, `Delay: 300ms`, real sleep; sender timeout 50 ms; first `Send` is `KindTransient`; second `Send` with the same key succeeds with `Replayed == true`; `GET /stats` shows `accepted.sms == 1`) and `TestHTTPAgainstMock_retriesConvergeUnderSeededFaults` (200 messages with distinct keys, rates `{0.1, 0.1, 0.05}`, short `Delay` and sender timeout, up to 10 attempts each, honoring `RetryAfter` through a no-op sleep: every message ends accepted and `accepted.sms + accepted.email == 200`, no duplicates and no losses).
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/provider/ 2>&1 | tail -30`. Expected: the new tests fail only if Tasks 1-4a have a gap; the first run may already pass because the code exists. If it passes immediately, break it once on purpose (for example make the mock record after sleeping) and show the ambiguous-timeout test go red, then restore.
- [ ] **Step 3: Run** `cd backend && go test -race -count=1 ./internal/provider/... 2>&1 | tail -30`. Expected: `ok` for `provider` and `provider/mockserver`.
- [ ] **Step 4: Commit** `test(provider): add shared contract suite and mock integration tests`.

### Task 5: Config and `cmd/mockprovider`

**Files:**
- Create: `backend/cmd/mockprovider/main.go`, `backend/internal/config/mockprovider.go`, `backend/internal/config/mockprovider_test.go`
- Modify: `.env.example`

**Interfaces:**
- Consumes: `mockserver.New`, `mockserver.Options`, `mockserver.Rates`.
- Produces: `config.MockProvider struct{ Addr string; Seed int64; RateLimit, ServerError, Delay float64; DelayDuration, RetryAfter time.Duration }`; `config.LoadMockProvider() (MockProvider, error)`. Env and defaults: `MOCK_PROVIDER_ADDR` `:9090`, `MOCK_SEED` `1`, `MOCK_RATE_LIMIT_RATE` `0.03`, `MOCK_SERVER_ERROR_RATE` `0.05`, `MOCK_DELAY_RATE` `0.05`, `MOCK_DELAY_MS` `3000`, `MOCK_RETRY_AFTER_SECONDS` `1`. Invalid numbers and non-positive durations are errors that name the variable. Rate bounds and the sum rule are **not** re-implemented here: the loader builds a `mockserver.Rates` and calls `Rates.Validate()`, then maps `*RatesError.Field` to the variable name (`rate_limit` to `MOCK_RATE_LIMIT_RATE`, `server_error` to `MOCK_SERVER_ERROR_RATE`, `delay` to `MOCK_DELAY_RATE`, `sum` names all three). `config` therefore imports `mockserver`. It must not require `DATABASE_URL`.
- `cmd/mockprovider`: loads config, logs the effective settings (seed and rates, no secrets involved), serves with `http.Server{ReadHeaderTimeout: 5s}`, shuts down gracefully on SIGINT/SIGTERM.

- [ ] **Step 1: Write failing tests**: `TestLoadMockProvider_defaults`, `TestLoadMockProvider_overrides` (`t.Setenv`), `TestLoadMockProvider_rejectsBadValues` (table: `MOCK_RATE_LIMIT_RATE=abc`, `=1.5`, `=-0.1`, rates summing 1.2, `MOCK_DELAY_MS=0`; error contains the variable name; for the sum case it contains all three rate variable names), `TestLoadMockProvider_noDatabaseURLNeeded`.
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/config/ 2>&1 | tail -20`. Expected: FAIL.
- [ ] **Step 3: Implement** the loader (calling `mockserver.Rates.Validate()` as described above) and `cmd/mockprovider/main.go`; add the variables above to `.env.example`.
- [ ] **Step 4: Run** `cd backend && go test -count=1 ./... 2>&1 | tail -30` and `cd backend && go vet ./... && go build ./... 2>&1 | tail`. Expected: all `ok` (DB tests need `make test-backend`; run that too), vet and build silent.
- [ ] **Step 5: Smoke the binary** (scratch, no commit): `cd backend && MOCK_SEED=7 go run ./cmd/mockprovider` in the background; `curl -s -XPOST localhost:9090/v1/sms -H 'Idempotency-Key: k1' -d '{"to":"+905551112233","body":"hi"}'` twice. Expected: same `message_id`, second response has `Idempotent-Replay: true`, `GET /stats` shows `accepted.sms: 1`, `replays: 1` (repeat with a fresh key if the first draw was an injected fault). Stop the process.
- [ ] **Step 6: Commit** `feat(provider): add mockprovider binary and env config`.

### Task 6: Compose, ADR-0003, docs and phase wrap-up

**Files:**
- Create: `docs/adr/0003-mock-provider-and-idempotency.md`, `ai-sessions/02-phase-2-mock-provider.md`
- Modify: `docker-compose.yml`, `DECISIONS.md`, `README.md`, `ai-sessions/README.md`, `.env.example` if compose needs more

**Interfaces:**
- Produces: compose service `mockprovider` (same `./backend` image, `command: ["mockprovider"]`, `restart: unless-stopped`, port `127.0.0.1:9090:9090`, env from the `MOCK_*` variables with the Task 5 defaults, healthcheck `wget -qO- http://127.0.0.1:9090/healthz` every 3 s). No `depends_on` (it needs no database).

- [ ] **Step 1: Write** the compose service.
- [ ] **Step 2: Verify from scratch** `docker compose down -v && docker compose up --build -d mockprovider`, then `docker compose ps` (expected: `healthy`), then two `curl` calls with one `Idempotency-Key` (same `message_id`, replay header on the second) and `curl -s localhost:9090/stats`. Then `docker compose up --build seed` (expected: exits 0, 5000 users) to confirm Phase 1 still works in the same stack, then `docker compose down -v`.
- [ ] **Step 3: Write ADR-0003** (context, decision, rejected alternatives, consequences). Decisions to record: fault draw is a pure function of `(seed, key, attempt)` rather than a shared RNG (deterministic under concurrency); idempotency keyed on the header with a payload fingerprint (422 on mismatch); delay fault records before sleeping so a client timeout is genuinely ambiguous; replays bypass fault injection; 429/5xx faults are not recorded, so retries can succeed; `Retry-After` parsed as integer seconds only; `Sender` error classes map the spec's retry policy; `Fake` implements the same idempotency semantics and one contract test runs against both; in-memory unbounded store; one sentence that the `clock` package arrives in Phase 6 and, because `Sleep` is injected, hard rule 2 is not violated in the meantime. Consequence line for Phase 6: the dispatcher must treat 422 (`KindPermanent`) as a permanent failure, not retry it. Rejected: shared `math/rand` stream (order-dependent), caching failures under the key (retries could never succeed), a global provider-side rate limiter (belongs to the dispatcher), `httptest`-only mock inside the server tests (no real binary to run in compose), a `clock` package now (Phase 6 scope).
- [ ] **Step 4: Update** `DECISIONS.md` (one row, link ADR-0003), `README.md` (status line, architecture bullets for `internal/provider`, `mockserver`, `cmd/mockprovider`, how to curl it, the `MOCK_*` knobs, remove "mock provider" from Not built yet), `ai-sessions/README.md` (Phase 2 row: goal, what the AI proposed, how it was verified or changed or rejected, from this session's actual outcomes).
- [ ] **Step 5: Session export (owner action).** The agent cannot produce the export. Ask the owner to run `/export` and save the result to `ai-sessions/02-phase-2-mock-provider.md`, then wait. When the file exists, check it for personal paths and addresses (`grep -nE '/Users/|@' ai-sessions/02-phase-2-mock-provider.md`), redact by hand, and run `make scrub-sessions`. Expected: clean. Do not commit the export until the scrub is clean.
- [ ] **Step 6: Run final gates**: `make test 2>&1 | tail -40` (with `-count=1` confirmed by running `cd backend && go test -race -count=1 ./... 2>&1 | tail -30` against `TEST_DATABASE_URL`), `make scrub-sessions`, `git status`. Expected: all green, tree clean apart from intended files.
- [ ] **Step 7: Commit** as three commits: `feat(docker): run the mock provider in compose`, `docs: record mock provider decisions (ADR-0003)`, `docs: add scrubbed Phase 2 session export` (last, after the owner supplied the file). Then stop and wait for the owner's approval to merge into `main`; do not push.

---

## Self-Review Notes
- Spec coverage: mock endpoints with 5xx, delay, 429 + `Retry-After` (Tasks 2, 3), env-tunable and seeded (Tasks 2, 5), `Idempotency-Key` replay (Task 3), `Sender` with real and fake implementations (Tasks 1, 4a, 4b), no network or key in tests (Global Constraints), compose service and from-scratch verification (Task 6). Queue, dispatcher, rate bucket, `clock` are Phase 6 by design.
- Type consistency: `Message`, `Result`, `Error`, `Kind` (Task 1) are used unchanged in Tasks 4a and 4b; `Rates`, `Fault`, `Decide` (Task 2) in Task 3; `Rates` and `RatesError` also in Task 5; `Options` (Task 3) in Task 5; wire routes and `Idempotent-Replay` header are defined once in Task 3 and consumed in Tasks 4a and 4b.
- Review Focus mapping: 1 to `TestServer_delayFaultRecordsThenReplays` and `TestHTTPAgainstMock_ambiguousTimeoutThenRetryIsOneSend`; 2 to `TestMessageValidate_missingKeyIsSentinel`, `TestServer_requiresIdempotencyKey`, `TestHTTPSender_missingKeyNeverHitsNetwork`; 3 to `TestServer_sameKeyDifferentPayloadIs422` (and `TestServer_failedAttemptDoesNotPinPayload` for its limit); 4 to `TestServer_concurrentSameKeyAcceptsOnce`; 5 to `TestHTTPSender_retryAfterParsing`.
