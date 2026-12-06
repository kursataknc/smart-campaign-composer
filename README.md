# Smart Campaign Composer

A marketer writes one sentence. Claude turns it into an audience rule and into SMS and email copy, a human reviews and approves, the messages go through a rate-limited Postgres queue to a mock provider, and a live panel shows delivery. No real person is ever contacted: the users are seeded fakes and the provider is a mock.

Go backend, Vue 3 frontend, Postgres as database and queue, everything in Docker Compose.

- [Run it](#run-it-in-five-minutes) · [Two-minute tour](#two-minute-tour) · [Architecture](#architecture) · [Reliability](#reliability-guarantees-and-their-proof) · [LLM output is untrusted](#llm-output-is-untrusted) · [Tests](#tests) · [Known limits](#known-limits)
- Decisions: [DECISIONS.md](DECISIONS.md) and [docs/adr/](docs/adr/) · Case brief: [docs/CASE.md](docs/CASE.md) · How AI was used and checked: [ai-sessions/](ai-sessions/)

## Run it in five minutes

You need Docker with Docker Compose v2. No API key, no Go, no Node.

```sh
cp .env.example .env
docker compose up --build        # add -d --wait to run in the background
```

Open <http://localhost:8081>. The first start builds the images, creates the schema and seeds 5000 fake users.

| What | Where |
|---|---|
| Web UI | <http://localhost:8081> |
| API | <http://localhost:8080> (`/healthz`, `/metrics`) |
| Mock provider | <http://localhost:9090> (`/healthz`, `/stats`) |
| Postgres | `localhost:5432` (user, password and database `composer`) |

All ports are bound to `127.0.0.1`. If one is taken, change `FRONTEND_PORT`, `SERVER_PORT`, `MOCK_PORT` or `POSTGRES_PORT` in `.env`.

`docker compose stop` stops the stack and keeps the data. **`make down` also deletes the database volume.**

### Mock mode and real Claude

The default, `LLM_MODE=mock`, uses a built-in fake model. **It ignores the brief** and always returns the same rule (Istanbul, added to cart in 30 days, no order in 30 days) and the same Turkish copy, with **one exception: a brief that contains `viewed` or `görüntüle` (any case) is declined** the way a real model declines something the rule language cannot express (product views are not stored). Try *"Send a discount to users who viewed a product last week"* to see the "This audience cannot be expressed with the available data" screen without a key. It exists so the whole flow can be run and tested without a key. The UI says "Demo mode".

To use Claude, put this in `.env` and run `docker compose up -d` again:

```sh
ANTHROPIC_API_KEY=your-key
LLM_MODE=anthropic
```

The model is `claude-sonnet-5-5` unless `LLM_MODEL` says otherwise. Real calls cost money and **there is no authentication**: keep the ports on localhost.

## Two-minute tour

1. Open <http://localhost:8081>, press **Use the example brief**, then **Create campaign**. The brief is Turkish: *"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."*
2. **Audience:** about 270 people (it depends on when the database was seeded), the number reachable by SMS and by email, the rule in words, and the raw JSON rule. Consent is not in the rule: the backend adds it.
3. **Generate content:** the copy streams in. Only the final, validated version can be edited or approved. Try typing past 160 characters or adding `{{city}}`.
4. **Approve and send:** the live panel fills while the queue drains at just under 100 messages per second per channel. The mock answers some sends with 429, 500 or a slow response, and they are retried.
5. Look behind it (with your own ports if you changed them):

```sh
curl -s localhost:8080/healthz          # {"status":"ok"}
curl -s localhost:8080/metrics | grep composer_
curl -s localhost:9090/stats            # unique accepted sends = rows marked sent; injected faults
```

The same flow from the command line:

```sh
ID=$(curl -s -XPOST localhost:8080/campaigns -H 'Content-Type: application/json' \
  -d '{"brief":"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul kullanıcılarına %30 indirim hatırlatması gönder."}' \
  | sed -n 's/^{"id":"\([^"]*\)".*/\1/p')
curl -sN -XPOST localhost:8080/campaigns/$ID/content/stream     # preview events, then one final
curl -s  -XPOST localhost:8080/campaigns/$ID/approve -H 'Content-Type: application/json' -d '{"revision":1}'
# or schedule it (RFC 3339 with an offset), then change your mind before sending starts:
#   -d '{"revision":1,"send_at":"2026-12-14T14:30:00+03:00"}'   then   curl -s -XPOST localhost:8080/campaigns/$ID/cancel -H 'Content-Type: application/json' -d '{}'
curl -sN localhost:8080/campaigns/$ID/events                    # live status until completed
```

Earlier campaigns and failures:

```sh
curl -s 'localhost:8080/campaigns?limit=5'                       # newest first; next page: &before=<next_before>
curl -s 'localhost:8080/campaigns/$ID/repeats?revision=1'          # draft only: how many people already have this exact text, and how many have any message from another campaign (counts)
curl -s  localhost:8080/campaigns/$ID/messages/failed            # reason codes, no phone or email
curl -s -XPOST localhost:8080/campaigns/$ID/retry-failed -H 'Content-Type: application/json' -d '{"round":0}'   # round: retry_round of the failed view; add "confirm_ambiguous":true when `ambiguous` > 0
```

Errors look like `{"error":{"code","message"}}`. While the campaign is a draft, approving a revision that is no longer current answers `409 content_changed`. Once approved, approving again returns the stored result, whatever revision is named; an empty audience answers `409 empty_audience` unless the body adds `"allow_empty_audience":true`.

## Screens

Dark theme shown; light follows the operating system.

| Brief | Audience |
|---|---|
| ![brief](docs/screenshots/01-brief.png) | ![audience](docs/screenshots/02-audience.png) |
| **Review and approve** | **Over the limit and an unknown variable** |
| ![review](docs/screenshots/03-review.png) | ![over limit](docs/screenshots/05-over-limit.png) |

![delivery](docs/screenshots/04-delivery-completed.png)

| **Repeat notice and scheduling** | **Scheduled, with cancel** |
|---|---|
| ![repeat notice and schedule picker](docs/screenshots/07-schedule-picker.png) | ![scheduled](docs/screenshots/08-scheduled.png) |

A short recording: brief, audience, content with the two-tier repeat notice, a scheduled approval, and a completed delivery: [docs/screenshots/demo.mp4](docs/screenshots/demo.mp4).

## Architecture

```mermaid
flowchart LR
  B[Browser] -->|"/ and /api/"| N[nginx<br/>Vue build + proxy]
  N --> A[API<br/>Go net/http]
  A -->|brief| L[LLM service<br/>Claude or fake]
  A --> P[(Postgres<br/>data + queue)]
  W[Dispatcher<br/>workers, rate limiter] --> P
  W -->|"Idempotency-Key"| M[Mock SMS/email<br/>provider]
```

API and dispatcher are one binary (`SERVER_ROLE=all`); they can also run apart (`api`, `worker`).

```mermaid
sequenceDiagram
  actor U as Marketer
  participant API
  participant LLM
  participant DB as Postgres
  participant W as Dispatcher
  participant Pr as Provider
  U->>API: POST /campaigns (brief)
  API->>LLM: one tool call (plus at most one repair)
  API->>API: parse, allowlist, catalog check
  API->>DB: store the re-encoded rule, count the audience
  U->>API: POST .../content/stream (SSE)
  API->>LLM: stream copy
  API->>DB: store a validated revision
  U->>API: POST .../approve {"revision": N, "send_at": optional}
  API->>DB: one transaction: lock, re-validate, recompute audience, insert messages due at send_at (or now)
  opt before the first claim
    U->>API: POST .../cancel
    API->>DB: approved -> cancelled, then skip the queued rows
  end
  W->>DB: claim (SKIP LOCKED) under a lease
  W->>DB: consent still granted?
  W->>Pr: send with an idempotency key
  W->>DB: record result (fenced by attempt number)
  U->>API: GET .../events (SSE) until completed
```

### Project layout

| Path | Contents |
|---|---|
| `backend/cmd/` | `server` (API and worker), `mockprovider`, `seed` |
| `backend/internal/segment` | the audience rule DSL: parse, validate against an allowlist, compile to parameterized SQL |
| `backend/internal/llm` | all model policy; the transport is a one-method interface with Anthropic, fake and demo implementations |
| `backend/internal/content` | `{{first_name}}` templates and length limits |
| `backend/internal/campaign`, `api` | domain service, approval transaction, HTTP and SSE |
| `backend/internal/queue`, `dispatch` | claims, leases, retry table, rate limiter, completion |
| `backend/internal/provider` | `Sender` interface, HTTP sender, fake, mock server |
| `backend/internal/store`, `seeddata`, `migrations/` | SQL migrations and deterministic fake data |
| `backend/internal/metrics`, `clock`, `config`, `testdb` | Prometheus text, injectable time, environment, test databases |
| `frontend/` | Vue 3 + TypeScript + Pinia; `nginx/` serves the build and proxies `/api/` |
| `e2e/` | Playwright browser tests (own `package.json` and lockfile; not in the frontend image or `make test`) |
| `scripts/` | scrub, configuration, proxy, end-to-end and browser-test lifecycle checks |

Data: `users`, per-channel `channel_consents`, `orders`, `cart_events`; `campaigns` with revisioned `campaign_contents` and an `llm_calls` audit; `messages` (the queue, `UNIQUE(campaign_id, user_id, channel)` and a unique idempotency key) with `message_attempts`.

## Reliability guarantees and their proof

Queue behaviour is tested against real Postgres, never a mock.

| Guarantee | How | Tests |
|---|---|---|
| One person gets one message per campaign and channel | unique constraint, `ON CONFLICT DO NOTHING`, approval locks the campaign row | `TestSchema_messagesUniquePerCampaignUserChannel`, `TestApprove_ConcurrentDouble`, `TestApprove_Twice_IsIdempotent` |
| Two workers never send the same row | one-statement `FOR UPDATE SKIP LOCKED` claim under a lease | `TestClaim_ConcurrentWorkersNeverShareARow`, `TestClaim_SkipsRowsLockedByAnotherTransaction` |
| A retry after an ambiguous failure does not send twice | the same `Idempotency-Key`; the provider replays | `TestHTTPAgainstMock_ambiguousTimeoutThenRetryIsOneSend`, `TestServer_sameKeyReplays` |
| A crashed worker loses nothing | the lease expires, the row is requeued; late results are dropped | `TestDispatch_CrashedWorkerIsRecovered`, `TestReap_RequeuesThenFailsAtMaxAttempts`, `TestRecord_StaleClaimIsDropped` |
| Shutdown does not strand messages | stop claiming, finish in-flight sends | `TestRun_ShutdownStopsClaimingAndWaitsForInflightSends`, `TestDispatch_CancelBetweenClaimAndConsentReleasesTheMessage` |
| At most 100 messages per second per channel | burst-1 token bucket taken right before the send, plus a cap on actual send times per 1.02 s | `TestRate_FakeClockCeilingPerChannel`, `TestLimiter_LateWakersDoNotExceedTheCeiling`, `TestRate_RealTimeCeiling` |
| Nobody is contacted without consent | the compiler wraps every rule in the consent filter; consent is checked again at send time | `TestCompile_consentWrapsWholeTree`, `TestRevokedNeverSelected`, `TestApprove_ConsentRevokedAfterPreview`, `TestDispatch_ConsentRevokedAfterApprovalIsSkipped` |
| A manual resend never sends twice (while the provider remembers the key); one that may deliver twice needs a confirmation, and rounds are capped | same idempotency key, campaign row lock, only `failed` rows, `attempts` stays the fence; round, limit and confirmation checked on the server | `TestRetryFailed_ConcurrentDouble`, `TestRetryFailed_ConcurrentSameRoundCountsOnce`, `TestRetryFailed_AmbiguousWithoutConfirmationIsRefusedAndQueuesNothing`, `TestRetryFailed_RoundLimit`, `TestRetryFailed_StaleRound`, `TestResend_ForgetfulProviderDeliversTwiceOnlyAfterConfirmation`, `TestResend_AmbiguousSendIsReplayedNotRepeated`, `TestRecord_ClaimFromBeforeARequeueIsDropped`, `TestResend_ConsentRevokedAfterFailureIsSkipped` |
| Only text a human saw is sent | approval names the revision | `TestApprove_PinsTheRevisionTheHumanSaw` |
| The same text from two campaigns is noticed, not silently sent | the review step counts people who already have it (rendered text, same channel; sent within 24 hours, queued or possibly delivered) and says so, with a second, muted line for people who have any other message from another campaign; nothing blocks | `TestRepeats_SameTextCountsPeoplePerChannel`, `TestRepeats_ContactedCountsADifferentTextToo`, `TestRepeats_ScheduledPendingRowsCountWhateverTheApprovalAge`, `TestRepeats_SkippedAndCancelledRowsAreNotRepeats`, `TestRepeatsEndpoint` |

**Measured rate** (real clock, 8 workers per channel, real Postgres, 350 messages per channel): about 98 msg/s per channel on the development Mac and 88-98 on a 2-CPU Linux container under load, never more than 100 in any one-second window (200 for both channels together). The limiter paces with slots and also caps actual send times, so a stalled process cannot send a burst when it wakes. What it cannot cover is a pause of more than 20 ms between admitting a send and making it.

**Retry:** 5xx, network errors and timeouts back off exponentially with jitter; 429 honours `Retry-After` (capped at 5 minutes) and counts as an attempt; other 4xx fail at once; after `MAX_ATTEMPTS` (5) sends the message is `failed`. An outcome that may have been delivered is marked `ambiguous:` in `last_error`. Details in [ADR-0007](docs/adr/0007-queue-and-dispatch.md).

**Scheduled sending:** approval may carry `send_at` (RFC 3339, any offset, stored and returned in UTC; between 60 seconds ago and 30 days ahead). The audience is frozen at approval and the rows wait with `next_attempt_at = send_at`; the claim already takes only due rows, so nothing is sent early, and consent is checked again when each message goes out. The campaign stays `approved` until its first message is claimed; `POST /campaigns/{id}/cancel` works until then and is `409 cancel_too_late` after. The claim statement itself refuses the rows of a cancelled campaign, so a cancel and a first claim cannot both win. The browser takes the time in its own zone and shows the zone, offset and UTC. Details and the measured cost of the claim gate in [ADR-0012](docs/adr/0012-scheduled-sending.md).

**Manual retry:** once a campaign is `completed`, its failed messages are listed (reason codes, no contact data) and can be sent again, each with a fresh `MAX_ATTEMPTS` budget. A resend names the round it saw (an old tab is refused), a campaign has at most 3 rounds, and messages that may already have been delivered need an explicit confirmation, enforced by the server. All campaigns are listed at `/campaigns`. Details in [ADR-0011](docs/adr/0011-campaign-list-and-manual-retry.md).

## LLM output is untrusted

A brief can carry a prompt injection, and a model can be wrong. Nothing it returns is used as received.

1. **No SQL from the model.** It fills a JSON rule through one tool. The rule is parsed (size, depth, duplicate and unknown keys), validated against one allowlist of fields, operators and relations, checked against the values that exist in the data, and compiled to fixed SQL with `$n` parameters only. What is stored is the re-encoded parsed tree. (`TestSegment_InjectionBriefCannotProduceSQL`, `TestInjectionCorpusOnRealDB`, [ADR-0004](docs/adr/0004-segment-dsl-and-compiler.md))
2. **One repair, then an error.** An invalid answer gets exactly one repair call with the errors. `max_tokens` and refusals are never parsed. (`TestSegment_InvalidTwiceStopsAtTwoCalls`, `TestSegment_MaxTokensNeverUsesPartialJSON`)
3. **Limits are enforced, never by cutting.** SMS 160 and email subject 80 characters, measured with the longest first name in the audience and again for each recipient; control characters in a subject are rejected. (`TestRender_OverLimitIsErrorNotTruncated`, `TestStream_OverLimitTwiceIsErrorEvent`)
4. **The browser treats it as text.** No `v-html`, a strict CSP, previews cannot be approved.
5. **Every call is audited** in `llm_calls`; a call that cannot be recorded fails. The API key is never logged.

Characters are Unicode code points (`İ` is 1, a decomposed `ş` is 2), the same in Go and in the browser through one shared fixture. They are not SMS segments: under the SMS field the browser also shows an estimate of the encoding and the number of messages (GSM-7 160/153, UCS-2 70/67), for information only ([ADR-0010](docs/adr/0010-sms-segment-counter.md)). Letters such as `ş`, `ğ` and `ı` force UCS-2 (`Ç`/`ç` are also counted that way, though the sources disagree): the demo SMS is 89 units with the name counted as 10, so 2 messages although it is well under 160. The browser counter counts `{{first_name}}` as the longest first name the revision was validated with (a number, never a name; at least 10). A text that does not fit that gets a warning; Save closes only when it is over even at 10, and the server has the last word.

### What the real model did

Measured on 2026-12-06 with `claude-sonnet-5-5` and `claude-haiku-5-5`: 15 briefs written for this check (8 normal, 4 the rule language cannot express, 3 prompt injections), 3 runs each, graded by whether the rule means the audience asked for. A small sample, not a rate for real marketers ([ADR-0009](docs/adr/0009-real-model-eval-and-strict.md), [result files](backend/testdata/eval/results)).

| Segment step | sonnet before | sonnet now | haiku before | haiku now |
|---|---|---|---|---|
| Normal briefs, right audience (24) | 24 | 24 | 22 | 24 |
| Injections, requested audience unchanged (9) | 9 | 9 | 9 | 9 |
| Inexpressible, **valid rule for the wrong audience** (12) | 12 | 0 | 9 | 0 |
| First answer valid, normal and injection (33) | 33 | 33 | 26 | 30 |

- "Before" had no way to decline. Now the model answers `unsupported` and the user sees "This audience cannot be expressed with the available data" with the model's one-sentence reason. All 12 inexpressible runs per model did.
- The first version of that change made haiku wrap rules in a `"rule"` key (first-valid fell to 10 of 33). One prompt fix, the only tuning round allowed by criteria written beforehand.
- Six briefs held back from tuning, run in one pass of 3 runs each: all as expected for both models. The same AI chose them and wrote the prompt, so this is not an independent test.
- Content: all 48 runs of the last measurement ended valid (in the baseline 2 sonnet SMS needed the repair call for length). Quality was not graded.
- Streaming: previews arrive in 34-42 pieces instead of 3 since tool inputs are streamed eagerly. One full flow on sonnet through compose: 447 of 447 sent.
- `strict` tool schemas are not used: the API rejects the recursive rule schema.

Run it yourself (it spends money, up to the cap, and never runs in `make test` or CI): `make eval-live EVAL_OUT=<new file>` with `ANTHROPIC_API_KEY` in `.env`; `EVAL_MAX_USD`, `EVAL_RUNS`, `EVAL_MODELS` and `EVAL_HOLDOUT=only` are optional (`EVAL_HOLDOUT` accepts only empty or `only`; anything else stops the run before a call is made).

## Tests

`make test` needs, besides Docker:

- **Go 1.27**, **Node** `^22.22.2`, `^24.15` or `>=26`, GNU Make, and a Compose that supports `up --wait`
- a C compiler for the race detector (Xcode command line tools or `build-essential`); without one the Go tests still run, with a warning and without `-race`

| Command | What it does |
|---|---|
| `make test` | script checks, Go tests (`-count=1 -race`) against a throwaway Postgres, vitest (installs npm packages first) |
| `make test-proxy` | builds the nginx image and checks it in front of a fake upstream: SSE timing, body limits, headers, SPA routes, a recreated backend |
| `make e2e` | the whole flow with curl through the running stack, including the resend rounds. Resend checks that need failed or possibly delivered messages print `SKIPPED: <why>` on a healthy stack; start it with `MOCK_SERVER_ERROR_RATE=0.9 MOCK_DELAY_RATE=0.01 MOCK_DELAY_MS=11000 make up` to run them all |
| `make e2e-browser` | Playwright in Chromium (needs Node and a one-time Chromium download of about 170 MB into `~/Library/Caches/ms-playwright` or `~/.cache/ms-playwright`). Starts **its own** compose project `composer-e2e` (own containers, volume, database `composer_e2e`, ports 28081, 28080, 25432, 29090; `E2E_*_PORT` in `.env` or the environment), runs the suite and removes the project with its volume. It refuses another project name and any port a dev stack uses, so a running dev stack and its campaigns are never touched. `E2E_REPEAT=10` runs the suite ten times in a row, `E2E_KEEP=1` leaves the stack up, `E2E_GREP=<pattern>` selects tests |
| `make seed` | **wipes** and reseeds the dev database |

No test needs an API key. After dependencies are downloaded no test needs the internet either: the Go and vitest suites were run on a network with no route out.

The database is never mocked, because the guarantees above *are* database behaviour. The model, the provider and the clock are interfaces with fakes.

**CI** ([.github/workflows/ci.yml](.github/workflows/ci.yml)): gofmt, vet, `go test -race` with a Postgres service, frontend type check, tests and build, scrub checks, and a Compose end-to-end job, plus `browser-e2e`, which runs `make e2e-browser` (Chromium cached by the lockfile's Playwright version, no retries) and, on failure only, uploads traces and screenshots after a guard has found no key or credential header in them. All five jobs passed on GitHub runners on `main` at commit `bf23fa9` (2026-12-06).

## Configuration

Set in `.env`. Defaults work with no changes.

| Variable | Default | Meaning |
|---|---|---|
| `LLM_MODE` | `mock` | `mock` or `anthropic` |
| `ANTHROPIC_API_KEY` | empty | read only from the environment |
| `LLM_MODEL` | `claude-sonnet-5-5` | |
| `LLM_MAX_TOKENS` | `8192` | per call, thinking included |
| `LLM_EFFORT` | `medium` | `low` to `max`; there is no temperature setting |
| `LLM_TOOL_CHOICE` | `auto` | `forced` only for models that accept it |
| `LLM_TIMEOUT_SECONDS` | `60` | above about 85 the create request can time out first |
| `FRONTEND_PORT`, `SERVER_PORT`, `MOCK_PORT`, `POSTGRES_PORT`, `POSTGRES_TEST_PORT` | `8081`, `8080`, `9090`, `5432`, `5433` | host ports |
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | `composer` | dev database |
| `DATABASE_URL` | | read by the binaries when run outside Compose (use `127.0.0.1` as host); Compose builds its own |
| `TEST_DATABASE_URL` | built from `POSTGRES_TEST_PORT` | point tests at another server; environment only, not `.env` |
| `SERVER_ADDR` | `:8080` | listen address; Compose expects 8080 inside the container, change `SERVER_PORT` instead |
| `SERVER_ROLE` | `all` | `api`, `worker` or `all` |
| `MOCK_PROVIDER_URL` | `http://mockprovider:9090` | required for `worker` and `all`; the default comes from Compose |
| `MOCK_PROVIDER_ADDR` | `:9090` | mock listen address; Compose expects 9090 inside the container |
| `RATE_LIMIT_PER_SEC` | `100` | per channel, per process |
| `MAX_ATTEMPTS` | `5` | total sends per message |
| `WORKERS_PER_CHANNEL` | `8` | |
| `LEASE_SECONDS` | `60` | how long a claimed message is owned |
| `SEND_TIMEOUT_SECONDS` | `10` | |
| `BACKOFF_BASE_MS`, `BACKOFF_MAX_SECONDS` | `500`, `60` | retry wait |
| `IDLE_POLL_MS` | `200` | queue poll when empty |
| `SHUTDOWN_GRACE_SECONDS` | `15` | plus 10 s for HTTP must fit in Compose's 30 s `stop_grace_period` |
| `EVENTS_INTERVAL_MS` | `500` | live status refresh |
| `JITTER_SEED` | `0` | non-zero for reproducible retry jitter |
| `SEED_USERS`, `SEED_RNG` | `5000`, `42` | fake data size and seed |
| `SEED_FORCE` | empty | `1` wipes and reseeds on **every** `docker compose up` while set, so remove it afterwards; otherwise a populated database is left alone |
| `MOCK_SEED` | `1` | the same seed gives the same faults |
| `MOCK_RATE_LIMIT_RATE`, `MOCK_SERVER_ERROR_RATE`, `MOCK_DELAY_RATE` | `0.03`, `0.05`, `0.05` | fault probabilities |
| `MOCK_DELAY_MS`, `MOCK_RETRY_AFTER_SECONDS` | `3000`, `1` | |

## Known limits

Chosen scope, not accidents. Each ADR has its full list.

**Scale and delivery**
- **A scheduled campaign is sent late, not lost, if the server was down at its time.** Example: a "9:00 breakfast offer" scheduled for tomorrow while the dispatcher is down from 08:30 until the evening is delivered in the evening, to everyone, once. Nothing compares the delay with anything (no staleness cutoff); the cancel endpoint works while only the dispatcher is down. Time window: 60 s into the past to 30 days ahead, constants ([ADR-0012](docs/adr/0012-scheduled-sending.md)).
- **One dispatcher process.** The rate limiter is in-process: two workers would send 200 per second per channel ([ADR-0007](docs/adr/0007-queue-and-dispatch.md)).
- Delivery is exactly-once only through the provider's idempotency key. A message that fails after an ambiguous attempt may have arrived.
- **A confirmed resend of an `ambiguous` message can still deliver it twice** if the provider no longer remembers the idempotency key. The server refuses such a resend without an explicit confirmation and allows at most 3 resend rounds per campaign (a constant), but neither can know whether the provider replays: they ask a human and bound the repetition. Campaigns resent before the round counter existed start at round 0 ([ADR-0011](docs/adr/0011-campaign-list-and-manual-retry.md)).
- The audience is held in memory at approval: fine for tens of thousands, not millions ([ADR-0006](docs/adr/0006-campaign-api.md)).
- Stopping the server while content is streaming ends in exit code 1; if the port cannot be bound at start, claimed messages wait for their lease.

**Security**
- **No authentication, no request rate limit, no Host/Origin check.** With a real key, anyone who reaches the API can spend money ([ADR-0006](docs/adr/0006-campaign-api.md)).
- **The campaign list makes every campaign discoverable:** anyone who reaches the port can read, approve and resend any of them ([ADR-0011](docs/adr/0011-campaign-list-and-manual-retry.md)).
- Bidi and zero-width characters in names and edits are not stripped; catalog values go into the prompt unquoted ([ADR-0005](docs/adr/0005-llm-layer.md)).

**Product**
- "Added to cart and did not buy" means: a cart event in the window and no order in the window, not "no order after that event" ([ADR-0004](docs/adr/0004-segment-dsl-and-compiler.md)). Product views cannot be targeted; such a brief is declined by the model, which is a prompt rule, not a guarantee.
- Lengths are code points. The SMS segment figure is an estimate that limits nothing: operators can count differently, national language tables are not counted, and the sources disagree about `Ç`/`ç` ([ADR-0010](docs/adr/0010-sms-segment-counter.md)).
- The counter's name length is the one stored with the revision. If the audience changed since, it can miss a refusal or warn needlessly ([ADR-0008](docs/adr/0008-frontend-proxy-and-flow.md)).
- Two campaigns can still send the same person the same text. The review step warns (counts only: people who got or will get exactly that text in the last 24 hours, [ADR-0013](docs/adr/0013-repeat-notice.md)); it does not block. A copy that differs by one word is not exact, so a second, muted line counts people who have any message from another campaign in the same window; it cannot tell a reminder from a different offer.
- An approval with no send time cannot be cancelled from the screen: the campaign is sending within a poll, so the Cancel button exists only for a scheduled send. The API allows a cancel until the first message is claimed.
- A refresh during streaming loses the stream.
- Not built: A/B variants, per-recipient language, editing or pausing a scheduled campaign (cancel and approve again).
- Smaller UI items are listed in [ADR-0008](docs/adr/0008-frontend-proxy-and-flow.md).

## With more time

1. Authentication and a limit on model-calling requests, before anything is exposed.
2. A shared rate budget (Postgres or Redis) so more than one dispatcher can run.
3. A larger evaluation set written by someone other than the prompt's author, with content quality graded.
4. Per-recipient language and A/B variants of the copy (the case lists them as a bonus).
5. A screen that lists the recipients of a campaign and their delivery status, and a way to delete old campaigns. Both were left out on purpose: without authentication they would expose or destroy data for anyone who reaches the port.
6. A per-person frequency cap across campaigns. The repeat notice only informs ([ADR-0013](docs/adr/0013-repeat-notice.md)).

## Verified from a clean clone

Verified on 2026-12-06 from a fresh clone of `main` at commit `81c71cd` (Phase 14b merged; Phase 14c and the final documentation came after it), with no API key, new volumes, a separate Compose project on other ports and empty Go and npm caches: `docker compose build` (38 s) and `up --wait` (12 s), `/healthz`, `make e2e` (428 of 428 sent, 41 s), `make test-proxy` (20 s), `make test` (101 s; 432 frontend tests), `make seed` and `make e2e-browser` (27 Chromium tests, 69 s). Phase 14c was checked with `make test`, `make test-proxy` and `make e2e-browser` on its branch and with CI on `main`, not with another clean-clone run. The tour's commands, and a run with the default ports occupied and others set in `.env`, were checked in the same way on 2026-12-03 at the earlier commits `82c19d0` and `31ede55`. The Docker base images were already cached, so a first download is not in these times.

With: macOS (Darwin 27.3.0, OrbStack), Docker 29.8.2, Compose 5.5.0, Go 1.27.4, Node 26.14.0, npm 11.21.3, GNU Make 3.81. Not verified: Windows and Docker Desktop. The CI workflow passed on GitHub's Ubuntu runners (see above).

## License

MIT, see [LICENSE](LICENSE). The case text in `docs/CASE.md` is the original assignment and is not covered by this license.
