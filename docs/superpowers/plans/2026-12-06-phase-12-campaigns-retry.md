# Phase 12: Campaign List, Failed Messages, Manual Retry — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:executing-plans (the owner chose Native execution), with superpowers:test-driven-development. Steps use checkbox (`- [ ]`) syntax.

**Goal:** A marketer can find earlier campaigns, see which messages failed and why, and send the failed ones again without anyone receiving a message twice.

**Architecture:** Two read endpoints (campaign list, failed messages) and one write (`POST .../retry-failed`). The retry is one transaction: lock the campaign, requeue its `failed` rows, move `completed -> sending`; the existing dispatcher and sweep do the rest. Attempt numbers stay monotonic and each retry round gets its own budget through a new `messages.attempt_base`.

**Tech Stack:** Go + pgx, Postgres, Vue 3 + Pinia + vitest. No new dependency.

**Spec:** `docs/CASE.md`, ADR-0006, ADR-0007, ADR-0008, and the Phase 12 line of the second-round roadmap (owner's planning file): paged and capped list; no phone or email in responses; manual retry needs a `completed -> sending` edge; decide how retry affects `MAX_ATTEMPTS`; idempotency key stays the same; consent re-checked at send; concurrent double-retry test.

## Global Constraints

- Code, comments, commits, docs in English; no home-directory paths in docs.
- TDD: show RED before implementing. Real Postgres, `-count=1 -race`. No API key, no network.
- No response of the new endpoints carries phone, email, name, rendered body, rendered subject or raw `last_error`.
- The idempotency key of a message never changes. Consent is re-checked at send time.
- "Now" comes from `clock.Clock` (ADR-0007 D1).
- Do not run `make down` or `make test-proxy`; touch no other worktree or its containers. No push, no merge (the planning session does both). The session export (`12-phase-12-campaigns-retry.md`) is the owner's.
- Commits: Conventional Commits, explicit paths, `make scrub-sessions` first, `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`.

## Decisions (D1-D3 approved by the owner, 2026-12-06)

- **D1 Retry budget.** `attempts` is never reset: it is the fence of `queue.Record` (`status='sending' AND attempts=$claim`). Resetting it would let a stalled worker's old claim match a new one, and would repeat `message_attempts.attempt_no`. Migration `0005` adds `messages.attempt_base int NOT NULL DEFAULT 0`; retry sets `attempt_base = attempts`; the retry policy and the reaper count `attempts - attempt_base`. So each manual retry gets a fresh `MAX_ATTEMPTS` and backoff restarts. Rejected: resetting `attempts`; exactly one extra send per retry (no migration, but one 5xx fails it again); no limit.
- **D2 Retry only from `completed`.** Anything else is `409 invalid_state`. `completed` with nothing failed answers `200 {"requeued":0}` and changes nothing. All `failed` rows are requeued, permanent ones included (each costs at most the round's budget); `skipped` rows never. Rejected: retry while `sending` (the completion sweep could complete the campaign over freshly requeued rows); picking single messages.
- **D3 The list makes ids discoverable.** There is no authentication, and until now an unguessable UUID was the only thing between a visitor of the port and someone else's brief, content, approve and now retry. Ports are bound to localhost; recorded as a known limit in ADR-0011 and README. Rejected: auth in this phase (deferred by the owner); a list without ids.
- **D4 List paging** is keyset on `(created_at DESC, id DESC)`: `?limit=` 1..100 (default 20), `?before=<campaign id>`. Bad value: `400 invalid_request`. Unknown cursor: empty page.
- **D5 Failed view** returns, per message: `id, user_id, channel, tries` (`attempts - attempt_base`)`, outcome` (latest `message_attempts.outcome`, a fixed code)`, http_status, ambiguous`. `ambiguous` is true if **any** attempt of the message was `ambiguous`, `timeout_ambiguous`, `transport_ambiguous` or `lease_expired`, not only the last one.
- **D6 Retry needs a JSON body** (`{}`), so a cross-origin page cannot trigger resends without a preflight (ADR-0006 request limits). No new error codes.
- **D7 UI:** its own route `/campaigns` linked from the header; Home keeps "Continue your last campaign". Failed messages and the "Resend failed messages" button live in the delivery panel. The word is "resend" in code: `retry` already means two other things there.

## Review Focus

1. Retry after the provider forgot the key (mock restart, real provider's key lifetime): an `ambiguous` message may arrive twice. Cannot be prevented here; the UI warns with the ambiguous count and ADR-0011 says so. Test: warning shown (Task 5).
2. The user's phone or email changed since the first send: same key, other payload, provider answers 422; the row must end `failed`, not loop. Test in Task 2.
3. Double click, or a second tab with a stale "completed" screen: one requeue, the other gets `409` and the page re-reads. Tests in Tasks 2 and 5.
4. The delivery panel's event source is already closed after `completed`: after a resend it must reconnect, or the page looks frozen. Test in Task 5.
5. A campaign with thousands of failures or thousands of campaigns: both reads stay capped and paged, one query per page, no per-row lookups. Tests in Tasks 3 and 4.

---

### Task 1: Migration and per-round attempt budget

**Files:** Create `backend/migrations/0005_manual_retry.sql`; modify `backend/internal/queue/queue.go`, `backend/internal/dispatch/dispatch.go`; tests in `queue_test.go`, `dispatch_test.go`.

**Interfaces — Produces:** `queue.Claimed.AttemptBase int`; `queue.RequeueFailed(ctx context.Context, tx pgx.Tx, campaignID string, now time.Time) (int, error)`.

Migration: the column above, `CREATE INDEX message_attempts_message_idx ON message_attempts (message_id, id)`, `CREATE INDEX campaigns_created_idx ON campaigns (created_at DESC, id DESC)`.

`RequeueFailed`: `status='queued', next_attempt_at=now, locked_until=NULL, attempt_base=attempts` where `campaign_id=$1 AND status='failed'`. `attempts`, `idempotency_key`, `last_error` untouched; no `message_attempts` row (metrics count every non-`sent` outcome as a provider error).

- [ ] Write failing tests:
  - `TestRequeueFailed_OnlyFailedRowsOfTheCampaign`: sent, skipped, queued and another campaign's failed row unchanged; requeued rows keep `attempts` and key; `attempt_base = attempts`; due at the fake clock's now.
  - `TestRequeueFailed_ConcurrentRequeuesEachRowOnce`: two transactions; counts sum to the number of failed rows.
  - `TestRecord_ClaimFromBeforeARequeueIsDropped`: claim, reap to `failed`, requeue, claim again; `Record` with the first claim returns `applied=false`.
  - `TestReap_CountsTriesOfTheCurrentRound`: `attempt_base=5, attempts=6`, max 5, expired lease: requeued, not failed.
  - `TestReap_ResentMessageWithExpiredLease`: fail, `RequeueFailed`, claim, let the lease expire: requeued while the round has tries left, `failed` only when `attempts - attempt_base` reaches the maximum.
  - `TestDispatch_ResentMessageGetsAFreshBudget`: always-500 sender, `MaxAttempts` 3: fails at attempts 3; requeue; fails again at attempts 6, attempt numbers 1..6, backoff of attempt 4 equals that of attempt 1 (fixed jitter).
- [ ] `go test ./internal/queue/ ./internal/dispatch/ -count=1 -race` — RED.
- [ ] Implement: migration; `claimSQL` returns `attempt_base`; `decide(sendErr, c.Attempts-c.AttemptBase, …)`; `reapSQL` compares `e.attempts - e.attempt_base >= $2`.
- [ ] Same command — PASS.
- [ ] Commit `feat(queue): requeue failed messages with a per-round attempt budget`.

### Task 2: State edge, retry service and endpoint

**Files:** Modify `campaign/status.go`, `status_test.go`, `api/api.go`, `api/handlers.go`; create `campaign/retry.go`, `retry_test.go`, `api/retry_test.go`, `dispatch/resend_test.go`.

**Interfaces — Consumes:** `queue.RequeueFailed`. **Produces:** `(*campaign.Service).RetryFailed(ctx, id string) (requeued int, c Campaign, err error)`; `POST /campaigns/{id}/retry-failed`, body `{}` → `200 {"requeued":N,"campaign":<campaignDTO>}`.

One transaction: `loadHead(ctx, tx, id, true)`; status must be `completed` (else `ErrInvalidState`); `RequeueFailed`; if 0, roll back and return; `Transition(completed, sending)`; `UPDATE campaigns SET status='sending' WHERE id=$1 AND status='completed'`; commit.

- [ ] Failing tests:
  - status matrix: add `{StatusCompleted, StatusSending}: true`.
  - `TestRetryFailed_RequeuesAndReopens`, `_NothingFailedChangesNothing`, `_WrongStateIsRefused` (draft, approved, sending), `_NotFound`.
  - `TestRetryFailed_ConcurrentDouble`: exactly one call returns N, the other `ErrInvalidState`; each row `attempt_base` = its old `attempts`.
  - `TestRetryFailed_WaitsForTheCampaignLock`: another transaction holds the row and sets `sending`; the call blocks, then returns `ErrInvalidState` (this one sees the lock; the concurrent test alone may not).
  - `TestRetryFailed_SweepRunningAlongsideNeverCompletesOverQueuedRows`: loop sweep against retry; never `completed` with a `queued` row.
  - `resend_test.go`: `TestResend_AmbiguousSendIsReplayedNotRepeated` (mock server accepts, client times out until `failed`; resend; outcome `replayed`, accepted count still 1), `TestResend_ConsentRevokedAfterFailureIsSkipped`, `TestResend_ChangedAddressEndsFailedNotLooping`, ending in each case with the campaign `completed` again after a sweep.
  - API: 200 shape, 409, 404, 415 without content type, 400 for an unknown field, events stream of a resent campaign no longer closes on the first snapshot, follows it back to `completed` and then closes.
- [ ] RED, implement, `go test ./... -count=1 -race 2>&1 | tail -30` PASS.
- [ ] Commit `feat(api): resend the failed messages of a completed campaign`.

### Task 3: Campaign list

**Files:** Create `campaign/list.go`, `list_test.go`; modify `api/api.go`, `handlers.go`; `api/list_test.go`.

**Interfaces — Produces:** `(*campaign.Service).List(ctx, ListOptions{Limit int; Before string}) (items []ListItem, next string, err error)`; `GET /campaigns` → `{"campaigns":[{id,brief,status,model,created_at,approved_at,messages:{total,sent,failed,skipped}}],"next_before":string|null}`.

One statement: page the campaigns first, then join the aggregated message counts of that page. The brief is returned whole (never cut; the UI wraps it).

- [ ] Failing tests (insert explicit `created_at`; the column defaults to the database's `now()`): order and tie-break; two pages cover every row once while a newer campaign is inserted between them; `limit` default 20, 100 accepted, `0`, `101`, `x` → 400; malformed `before` → 400; unknown → empty; counts per campaign; empty database → `[]`, not `null`; `TestList_NoContactDataInTheBody` (no seeded phone, email or name anywhere in the raw response).
- [ ] RED, implement, PASS. Commit `feat(api): paged campaign list`.

### Task 4: Failed messages

**Files:** Create `campaign/failed.go`, `failed_test.go`; modify `api/api.go`, `handlers.go`; `api/failed_test.go`.

**Interfaces — Produces:** `(*campaign.Service).Failed(ctx, id string, FailedOptions{Limit int; After int64}) (FailedPage, error)`; `GET /campaigns/{id}/messages/failed?limit=&after=` → `{"total":N,"ambiguous":M,"messages":[D5 fields],"next_after":int|null}`, ordered by message id, `limit` as in D4.

- [ ] Failing tests: only this campaign's `failed` rows; latest outcome and `http_status` (null when 0); `ambiguous` when an earlier attempt was ambiguous and the last was `transient`; `lease_expired` counts; paging and bad parameters; 404; `total`/`ambiguous` cover all pages; no phone, email, name, body or `last_error` text (seed a recognisable `last_error`) in the raw response.
  - `TestFailed_ProviderEchoingContactDataStaysPrivate`: a fake HTTP provider answers 422 (and 500) with the recipient's phone/email in its error body; drive it through the real `HTTPSender` and dispatcher, then assert neither value is in the endpoint's raw response.
- [ ] RED, implement, PASS. Commit `feat(api): failed messages of a campaign without contact data`.

### Task 5: Frontend

**Files:** Modify `api/types.ts`, `api/client.ts`, `router.ts`, `App.vue`, `stores/campaign.ts`, `components/LivePanel.vue`, `styles/base.css`, `test/fakes.ts`; create `views/Campaigns.vue`, `components/FailedMessages.vue` and their tests.

**Interfaces — Produces:** `client.listCampaigns(before?)`, `client.failedMessages(id, after?)`, `client.retryFailed(id)`; store `resendFailed(): Promise<void>` with `resending: boolean`, `resendError: string | null`.

- [ ] Failing tests: list renders rows with links to `/c/:id`, "Load more" appends, empty and error states, hostile brief shown as text, axe; failed table shows channel, user id, a plain sentence per outcome code (unknown code → generic), paging; ambiguous warning only when `ambiguous > 0`; button only when status is `completed` and failed > 0; double click sends one request; success creates a new `FakeEventSource` and moves focus to the status; that new source shows `sending` and then `completed` again; `invalid_state` re-reads the campaign; an answer for a campaign the user left is dropped.
- [ ] `npm test` RED, implement, `npm test && npm run build` PASS (incl. `vue-tsc`).
- [ ] Commit `feat(web): campaign list, failed messages and resend`.

### Task 6: Verification, mutations, review

- [ ] `make test` full output tail.
- [ ] Extend `scripts/e2e-smoke.sh`: the new campaign appears in the list; failed endpoint answers 200; resend answers 200 and the campaign ends `completed`. Run `make e2e` against this worktree's stack (own ports), then `docker compose stop`.
- [ ] Mutation proof, each must turn a named test red, then revert: drop `AND status='failed'` in `RequeueFailed`; reset `attempts = 0` there; drop `FOR UPDATE` in `RetryFailed`; allow `sending`; reaper back to `e.attempts >= $2`; dispatcher passes `c.Attempts`; `ambiguous` from the last attempt only; remove `live.connect` after resend; remove the double-click guard.
- [ ] One manual look in Chrome at the list and the resend.
- [ ] Fresh reviewer on the most capable model over the branch; fix findings with a RED test first.

### Task 7: Documentation

- [ ] `docs/adr/0011-campaign-list-and-manual-retry.md` (D1-D7, rejected alternatives, known limits: no auth over discoverable ids, key lifetime, no limit on retry rounds).
- [ ] "Updated" notes: ADR-0006 (state machine edge), ADR-0007 (attempt bound per round; "no manual requeue" resolved), ADR-0008 (G2 resolved).
- [ ] DECISIONS row with alternatives; README (the discoverable-ids risk of the list as a Known limit; endpoints, a Reliability row for "a manual resend never sends twice", remove the two resolved Known limits, narrow "With more time" item 5 to scheduled sending); `ai-sessions/README.md` row (export to be added by the owner).
- [ ] `make scrub-sessions`, grep docs for home paths, commit `docs: record the campaign list and manual retry (ADR-0011)`.
