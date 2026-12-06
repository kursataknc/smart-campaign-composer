# Phase 12b: Manual Retry Hardening Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Narrow the two known limits of the Phase 12 manual retry: a possible double delivery of `ambiguous` messages, and an unbounded number of rounds started from a stale tab. Also fix a false `all_recipients_skipped` warning.

**Architecture:** `campaigns.retry_rounds` counts completed resend rounds. `RetryFailed` takes `RetryOptions{Round, ConfirmAmbiguous}`. Under the existing campaign row lock it checks, in this order: state, round (stale tab), limit, ambiguous confirmation. Each failure is a distinct 409 code. The UI sends the round it saw (from the failed page) and a checkbox value. Double delivery by a provider that forgot the key stays possible; we gate it and say so, we do not prevent it.

**Tech Stack:** Go, pgx, Postgres (real, `TEST_DATABASE_URL` on 5433), Vue 3 + Pinia + vitest, bash e2e.

**Spec:** the owner's Phase 12b brief (this session's first message); contracts read from `docs/adr/0011-campaign-list-and-manual-retry.md`, `backend/internal/campaign/{retry,failed,progress}.go`, `backend/internal/queue/requeue.go`, `backend/internal/api/handlers.go`, `frontend/src/components/FailedMessages.vue`, `frontend/src/stores/campaign.ts`.

## Global Constraints

- Work only in `/Users/kursataknc/Developer/insiderone`, branch `feat/phase-12b-retry-hardening` (from main `ca539d5`); do not switch branches. Default ports (8080/8081/9090/5432/5433). Stop the stack with `docker compose stop`; `make down` only when the database volume should be deleted.
- Code, comments, commits, docs in English. Commits: Conventional, atomic, build never broken, end with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. No push, no merge.
- TDD: RED output shown, then GREEN. Tests run `-count=1 -race`, real Postgres, no API key, no network.
- Out of scope: excluding permanent failures, list cursor/total performance, `CONCURRENTLY`, Phase 13 scheduling.
- The idempotency key is not changed (ADR-0011 D4). Skipped rows are never requeued. Error text stays one fixed sentence per code (`api/errors.go`).

## Decisions made here (flag any you want changed)

1. **Round limit is the constant `campaign.MaxRetryRounds = 3`, not an env var.** It is a safety bound on how often a human can re-trigger sends, not a tuning knob; an env var would add a config surface, a validation test and an `.env.example` line for a value nobody should raise per deployment. Tests can still reach the boundary because the constant is exported. Round 3 passes, round 4 is refused (`retry_rounds` 0,1,2 may start; 3 may not).
2. **Request body:** `{"round": <int>, "confirm_ambiguous": <bool>}`. `round` is required (missing or negative: `400 invalid_request`). This breaks the Phase 12 `{}` body on purpose; README, e2e and the frontend client change with it. The body is still JSON, so D5 (CORS preflight) holds.
3. **Codes (all 409):** `retry_round_stale` (round differs from the campaign's), `retry_limit_reached` (round is current but already `>= MaxRetryRounds`), `retry_confirmation_required` (ambiguous failed messages exist and `confirm_ambiguous` is not true). `invalid_state` keeps its meaning. Check order is state, stale, limit, confirmation, so an old tab is told to reload before it is told anything else.
4. **The round the UI sees comes from the failed page** (`retry_round`, `max_retry_rounds` added next to `total` and `ambiguous`), read in the same request as the ambiguous count the user confirms.
5. **The counter moves only when messages are requeued** (`n > 0`), in the same transaction as the requeue. A retry with nothing failed is `200 {"requeued":0}` and burns no round.
6. **Migration `0007` is needed** (`retry_rounds int NOT NULL DEFAULT 0`, CHECK `>= 0`). Campaigns resent during Phase 12 start at 0, so they get a fresh budget; the earlier rounds were not counted and cannot be reconstructed. Stated in ADR and README.
7. **`all_recipients_skipped` fix:** the warning is false when a skipped message has an ambiguous attempt in its history (it may have been delivered before consent was withdrawn). The outcome list becomes one shared constant `queue.AmbiguousOutcomes` used by the failed view, `Progress` and the metrics gauge.

## Review Focus

- Two tabs both resend with the same round: exactly one counter increment, one requeue (the other gets `invalid_state` or `retry_round_stale`).
- `confirm_ambiguous: true` sent when nothing is ambiguous: accepted, no error.
- `confirm_ambiguous: true` but wrong round: still `retry_round_stale`; confirmation never bypasses round or limit.
- Retry with nothing failed at round 3: the limit check runs before the requeue (decision 3 order), so it answers `409 retry_limit_reached`, not `200 {"requeued":0}`. A test pins this.
- A failed message whose early attempt was ambiguous but whose last attempt was a clean 500 counts as ambiguous for the gate (same predicate as the failed view).
- Frontend: a 409 other than `invalid_state` must not be swallowed as "resent elsewhere" (`campaign.ts:199`).

---

### Task 1: Fix the false `all_recipients_skipped` warning

**Files:**
- Modify: `backend/internal/queue/queue.go` (add `AmbiguousOutcomes`), `backend/internal/campaign/failed.go` (use it in `historySQL`), `backend/internal/campaign/progress.go`, `backend/internal/metrics/metrics.go:94-98`
- Test: `backend/internal/campaign/progress_test.go`, `backend/internal/metrics/` (existing metrics test file)

**Interfaces:**
- Produces: `queue.AmbiguousOutcomes []string` = `ambiguous, timeout_ambiguous, transport_ambiguous, lease_expired` (the list now inlined in `historySQL`), plus a SQL-literal helper if needed.

- [ ] **Step 1: RED tests.** `TestProgress_SkippedAfterAmbiguousAttemptIsNotAllSkipped`: approved campaign, insert a `message_attempts` row with outcome `timeout_ambiguous` for one message, set every message `skipped`; assert `Progress.Warnings` is empty. Control: same without the attempt row still warns (existing test stays green). Same pair for the metrics gauge `composer_campaigns_all_skipped`.
- [ ] **Step 2: Run, show failure.** `cd backend && go test ./internal/campaign ./internal/metrics -run 'AllSkipped|Skipped' -count=1 -race 2>&1 | tail -30`. Expected: FAIL (warning present).
- [ ] **Step 3: Implement.** Add the shared constant; `Progress` runs one extra existence query (skipped message with an ambiguous attempt) only when the all-skipped candidate holds; metrics SQL gets the same `NOT EXISTS`. `historySQL` is built from the constant (behaviour unchanged, existing failed-view tests prove it).
- [ ] **Step 4: GREEN.** Same command plus `go test ./internal/... -count=1 -race 2>&1 | tail -30`.
- [ ] **Step 5: Commit** `fix(api): skipped-after-ambiguous is not an all-skipped campaign` (scope `store` if the metrics change dominates).

### Task 2: Round counter and confirmation gate in the domain

**Files:**
- Create: `backend/migrations/0007_retry_rounds.sql`, `backend/internal/provider/forgetful.go`, `backend/internal/campaign/retry_gate_test.go`, `backend/internal/dispatch/resend_forgetful_test.go`
- Modify: `backend/internal/campaign/retry.go`, `backend/internal/campaign/failed.go` (expose `RetryRound`, `MaxRetryRounds` on `FailedPage`), `backend/internal/campaign/campaign.go` or wherever `ErrInvalidState` lives (new errors), existing callers/tests of `RetryFailed`

**Interfaces:**
- Produces: `const MaxRetryRounds = 3`; `type RetryOptions struct{ Round int; ConfirmAmbiguous bool }`; `func (s *Service) RetryFailed(ctx, id string, o RetryOptions) (int, Campaign, error)`; `var ErrRetryRoundStale, ErrRetryLimit, ErrRetryConfirmation error`; `FailedPage.RetryRound, FailedPage.MaxRetryRounds int`; `provider.NewForgetful() *Forgetful` implementing `provider.Sender`, which delivers again every time it sees a key (records every delivery, exposes `Deliveries(key) int`).
- Consumes: `queue.RequeueFailed`, `queue.AmbiguousOutcomes` (Task 1).

- [ ] **Step 1: RED tests** (`retry_gate_test.go`, real Postgres, helper that builds a completed campaign with N failed messages, some with an ambiguous attempt row):
  - `TestRetryFailed_AmbiguousWithoutConfirmationIsRefusedAndQueuesNothing`: `ErrRetryConfirmation`; afterwards all failed rows still `failed`, `retry_rounds` 0, campaign `completed`.
  - `TestRetryFailed_AmbiguousWithConfirmationRequeues`: n equals failed count, `retry_rounds` 1, campaign `sending`.
  - `TestRetryFailed_NoAmbiguousNeedsNoConfirmation` and `..._ConfirmWithoutAmbiguousIsAccepted`.
  - `TestRetryFailed_EarlyAmbiguousThenCleanFailureStillNeedsConfirmation`.
  - `TestRetryFailed_RoundLimit`: loop rounds 0,1,2 succeed (re-fail the rows between rounds by SQL), round 3 returns `ErrRetryLimit` with `retry_rounds` still 3.
  - `TestRetryFailed_StaleRound`: round 1 on a campaign at 0 and round 0 on a campaign at 1 both `ErrRetryRoundStale`; stale beats limit and confirmation (confirm true and false).
  - `TestRetryFailed_LimitAppliesEvenWithNothingFailed` (Review Focus).
  - `TestRetryFailed_ConcurrentSameRound`: 8 goroutines, same round, `confirm=true`; exactly one success, `retry_rounds` is 1, requeued rows equal failed count; the rest get `ErrInvalidState` or `ErrRetryRoundStale`.
  - `dispatch/resend_forgetful_test.go`: `TestResend_ForgetfulProviderDeliversTwiceOnlyAfterConfirmation`: first send ends ambiguous and failed (provider delivered, answer lost); unconfirmed retry is refused and `Deliveries(key)==1`; confirmed retry runs and `Deliveries(key)==2`. The test comment states plainly that this double delivery is what the gate cannot prevent: it asks the human, nothing more.
- [ ] **Step 2: Run, show RED.** `go test ./internal/campaign ./internal/dispatch -run 'RetryFailed|Forgetful' -count=1 -race 2>&1 | tail -40`. Expected: compile errors, then assertion failures once stubs exist.
- [ ] **Step 3: Implement.** `0007`: `ALTER TABLE campaigns ADD COLUMN retry_rounds int NOT NULL DEFAULT 0 CHECK (retry_rounds >= 0);`. In `RetryFailed`, after the state check read `retry_rounds` from the locked row (`loadHead` or one `SELECT ... FOR UPDATE` already held), apply the order from decision 3, count ambiguous failed rows with the shared predicate, requeue, and when `n > 0` set `status='sending', retry_rounds = retry_rounds + 1` in the existing `UPDATE`. `Failed` returns the round and the constant.
- [ ] **Step 4: GREEN**, then `go vet ./... && go test ./... -count=1 -race 2>&1 | tail -30`.
- [ ] **Step 5: Mutation proof** (each must turn a named test red, then revert): remove the confirmation check; change `>=` to `>` in the limit check; drop the round comparison; move the counter increment outside the transaction or out of the `n > 0` branch. Record the output in the session notes.
- [ ] **Step 6: Commits:** `feat(store): retry_rounds column`; `test(provider): forgetful fake`; `feat(queue)` or `feat(dispatch)` for the gate with its tests.

### Task 3: API contract

**Files:**
- Modify: `backend/internal/api/handlers.go:148-163`, `backend/internal/api/errors.go`, `backend/internal/api/failed.go` (response fields), `backend/internal/api/errors_test.go`
- Test: `backend/internal/api/retry_test.go`, `backend/internal/api/failed_test.go`

**Interfaces:**
- Consumes: `campaign.RetryOptions`, the three errors (Task 2).
- Produces: `POST /campaigns/{id}/retry-failed` body `{"round","confirm_ambiguous"}`; codes `retry_round_stale`, `retry_limit_reached`, `retry_confirmation_required` (409) with fixed sentences; failed page JSON fields `retry_round`, `max_retry_rounds`.

- [ ] **Step 1: RED tests:** `{}` and missing `round` and negative `round` give `400 invalid_request`; unconfirmed ambiguous gives `409 retry_confirmation_required` and a follow-up `GET .../messages/failed` still shows every row failed (nothing queued); confirmed gives 200; stale and limit codes; the error table test lists the three new codes; failed page carries `retry_round` and `max_retry_rounds`; existing `retry_test.go` bodies updated to `{"round":0}`.
- [ ] **Step 2: Run, show RED.** `go test ./internal/api -count=1 -race 2>&1 | tail -30`.
- [ ] **Step 3: Implement** the handler (`Round *int` so absence is detectable) and map errors in `problem`; add the three sentences to `messages`.
- [ ] **Step 4: GREEN** (same command), then whole `go test ./... -count=1 -race`.
- [ ] **Step 5: Commit** `feat(api): resend takes the round and an ambiguity confirmation (ADR-0011)`.

### Task 4: Frontend

**Files:**
- Modify: `frontend/src/api/client.ts` (`retryFailed(id, {round, confirm_ambiguous})`), `frontend/src/api/types.ts` (`FailedPage.retry_round`, `max_retry_rounds`), `frontend/src/api/errors.ts` (three messages), `frontend/src/components/FailedMessages.vue`, `frontend/src/components/LivePanel.vue:30`, `frontend/src/stores/campaign.ts:187-210`, `frontend/src/test/fakes.ts`
- Test: `frontend/src/components/Resend.test.ts`, `frontend/src/stores/campaign.test.ts`, `frontend/src/api/client.test.ts`

**Interfaces:**
- Consumes: Task 3 API.
- Produces: `resendFailed(opts: {round: number; confirmAmbiguous: boolean}): Promise<boolean>`; `FailedMessages` emits `resend` with that payload.

- [ ] **Step 1: RED tests** (vitest): with `ambiguous > 0` the warning names the risk in plain words: "If the provider no longer remembers the key, these N people may receive the message twice", a checkbox "I understand and want to resend anyway" appears, and the button is disabled until it is checked; with `ambiguous == 0` there is no checkbox and the button is enabled; the emitted payload carries the page's `retry_round` and the checkbox state; when `retry_round >= max_retry_rounds` the button is disabled and a message says all rounds are used; `retry_round_stale` shows its message and rereads the list (new request to the failed endpoint); `retry_limit_reached` and `retry_confirmation_required` show theirs; only `invalid_state` still falls back to `getCampaign` (store test: `retry_round_stale` does not).
- [ ] **Step 2: Run, show RED.** `cd frontend && npx vitest run 2>&1 | tail -30`.
- [ ] **Step 3: Implement.** The checkbox state resets after every list reread.
- [ ] **Step 4: GREEN**, then `npm run typecheck` and `npm run build` (use the repo's script names).
- [ ] **Step 5: Commit** `feat(web): confirm ambiguous resends and show the round`.

### Task 5: e2e and documents

**Files:**
- Modify: `scripts/e2e-smoke.sh:105-113`, `docs/adr/0011-campaign-list-and-manual-retry.md`, `DECISIONS.md` (ADR-0011 row stays; add an "updated" line like the ADR-0008 one), `README.md` (curl example line 75, reliability table row 163, manual-retry paragraph line 170, Known limits lines 261-274), `ai-sessions/README.md` (row naming `12b-phase-12b-retry-hardening.md`, export left to the owner)

- [ ] **Step 1: e2e.** Read `$ROUND` and the ambiguous count from the failed page; assert `{}` gives 400; a wrong round gives 409 `retry_round_stale`; if ambiguous > 0, resend without confirmation gives 409 `retry_confirmation_required` and the failed total is unchanged; then resend with the right round and confirmation. Then repeat while failures remain, up to the limit, and assert the next call gives `retry_limit_reached`. **Open risk:** if the mock's failures are random, the stack may run out of failed rows before round 3 or never be ambiguous; then the script prints which assertion it skipped and why instead of silently passing. I will read the mock's rate knobs in `docker-compose.yml`/`.env` and pick settings that make permanent failures repeat, and say so in the report. The Go tests remain the proof for the paths e2e cannot reach.
- [ ] **Step 2: ADR-0011 "Updated" note:** decision (D9 round counter and limit 3 as a constant; D10 confirmation gate with its server-side enforcement and error order; D11 skipped-after-ambiguous is not all-skipped); rejected alternatives: warning text only (a direct API call or an old tab bypasses it), never resending ambiguous messages (the owner would lose messages that probably were not delivered, and a permanent block is not ours to choose), an env var for the limit, resetting the counter on success; Known limits rewritten: double delivery is still possible after a confirmed resend when the provider forgot the key, the limit bounds rounds not people, the counter starts at 0 for campaigns resent in Phase 12, no record of who confirmed.
- [ ] **Step 3: README** known limits and curl example updated to the new body; reliability row names the new tests.
- [ ] **Step 4: Run** `make scrub-sessions`, `make test` (exit 0), `make e2e` against the local stack (`make up` if needed).
- [ ] **Step 5: Commit** `test(ci): e2e covers the round limit and the confirmation` and `docs: ADR-0011 update for the resend gate`.

### Task 6: Independent review and browser check

- [ ] **Step 1:** Fresh reviewer on the strongest model over the whole branch diff (`superpowers:requesting-code-review`). For each Critical or Important finding, write a RED test first, then fix.
- [ ] **Step 2:** Browser check (checkbox gating, the three 409 messages, limit-reached state) with the Chrome tools if they connect to the stack's frontend on 8080; if they cannot, say so in the report instead of claiming it.
- [ ] **Step 3:** Final report: commit list, test and mutation output, reviewer findings, deferred minors, honest notes. No push, no merge.

## Self-review

- Spec coverage: item 1 (warning text) Task 4 + ADR; item 2 Tasks 2, 3, 4; item 3 Tasks 2, 3, 4, migration `0007`; item 4 Task 1. Tests: forgetful fake and honest-limit comment Task 2; limit 3/4, concurrency, stale tab Task 2 and 3; mutation proof Task 2 step 5; e2e Task 5.
- Types: `RetryOptions`, the three errors, `FailedPage.RetryRound/MaxRetryRounds` and the JSON names `retry_round`, `max_retry_rounds`, `round`, `confirm_ambiguous` are used identically in Tasks 2 to 5.
