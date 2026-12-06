# Phase 13: Scheduled Sending Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A marketer can pick a send time while approving; the campaign waits until then, goes out through the normal queue path, and can be cancelled until sending starts.

**Architecture:** Approval already freezes the audience and writes the `messages` rows, and `queue.Claim` already takes only rows with `next_attempt_at <= now`. So scheduling is `next_attempt_at = send_at` at approval plus a nullable `campaigns.send_at` for display and guards. A scheduled campaign is `approved` + `send_at` (no new status). Cancel is a new edge `approved -> cancelled`, possible only while no message was claimed (the first claim flips the campaign to `sending` in the same statement). The dispatcher re-checks "cancelled" at send time, next to consent.

**Tech Stack:** Go (net/http, pgx, real Postgres tests), Vue 3 + Pinia + vitest + axe, bash e2e.

**Spec:** the owner's Phase 13 brief (three fixed decisions: audience frozen at approval, cancel only before sending starts / 409 after, browser-local input and UTC storage with RFC 3339 API). Rules: `CLAUDE.md` hard rules 2, 3, 5. Contracts read in: `internal/campaign/{status,approve,retry,progress,service}.go`, `internal/queue/queue.go`, `internal/dispatch/dispatch.go`, `internal/metrics/metrics.go`, `internal/api/{errors,handlers,events}.go`, `frontend/src/{flow/machine.ts,components/ApproveBar.vue,stores/live.ts,api/types.ts}`.

## Evidence for the brief's "verify, don't assume" items

| Question | Finding (file) |
|---|---|
| Is the job just `next_attempt_at = send_at` at approval? | Yes for delivery. `enqueue(..., now)` already takes the time and writes it to `next_attempt_at` (`approve.go`); `claimSQL` filters `next_attempt_at <= $2` (`queue.go`). Everything else is guards (below). |
| Does Reap touch waiting rows? | No: it selects `status = 'sending'` only. Waiting rows are `queued`, not due. |
| Metrics queue depth | Already due-only: `status='queued' AND next_attempt_at <= $1` (`metrics.go`). Scheduled rows are in `composer_messages{status="queued"}` but not in `composer_queue_depth`. A test pins this. |
| Sweep | `NOT EXISTS queued/sending` keeps a campaign with waiting rows open. **Gap:** a scheduled campaign with zero rows (empty audience confirmed, or all over limit) would complete at once, before `send_at`. Fix: sweep skips campaigns with `send_at > now`. |
| Progress / all-skipped warning | `approved` with queued rows has no warning. **Gap:** after cancel, rows are skipped, so `allSkipped` (Progress and the metrics gauge) would warn "no message delivered because every recipient was skipped". Exclude `cancelled`. |
| Approve idempotency | A replay returns the stored campaign. **Gap:** validating `send_at` on a replay would reject a legitimate retry after the time passed. Validate only when the status is `draft`. |
| Resend (Phase 12) / gate (12b) | `RetryFailed` accepts only `completed`; a scheduled (`approved`) or `cancelled` campaign gets `invalid_state` 409 and `retry_rounds` does not move. Tests pin it; no code change. |
| SSE | Closes after `completed` only. **Gap:** `cancelled` is terminal too; the stream must close after it (and the frontend live store must stop reconnecting). |

## Decisions that need the owner (read these first)

1. **State:** `approved` + `send_at`, no `scheduled` enum value. `approved` already means "committed, nothing claimed yet"; the first claim flips it to `sending` atomically, which is exactly the "sending started" line the cancel rule needs. A new status would need `ALTER TYPE`, a second "not started" state next to `approved`, and a new edge into `sending`. "Scheduled" is derived: `approved && send_at != null`.
2. **Bounds (constants in `campaign`, not config):** `send_at >= now - 60s` (browser/server clock skew plus the time to click; inside the window it is just "send now") and `send_at <= now + 30 days` (the audience and copy are frozen at approval; a month-old frozen audience is stale and a typo in the year should fail loudly). Boundary values are accepted, one microsecond beyond is refused.
3. **Cancelled rows:** queued rows become `skipped` with `last_error = 'campaign cancelled'` (no new `message_status` value; `last_error` is never sent to clients, ADR-0011). Rejected: deleting rows (loses the audit of who was frozen in), a new enum value (touches every count, the UI and the metrics).
4. **Double cancel is idempotent:** a second cancel returns 200 with the cancelled campaign (same as a repeated approve). Cancel after sending started or after completion is `409 cancel_too_late`; cancel of a draft is the existing `409 invalid_state`.
5. **Approve replay keeps the stored time:** a replay with a different `send_at` returns the stored campaign unchanged; the response's `send_at` is the truth the UI shows.
6. **Known limit, no staleness cutoff:** if the server is down past `send_at`, the messages go out on the next start, however late. That follows "no message is lost"; a promotion sent days late is the cost. Documented in the README known limits. Say so if you want a cutoff instead (it would need a new `expired` outcome).
7. **Cancel window includes immediate approvals** until their first claim (milliseconds); the UI shows Cancel whenever status is `approved`.

## Global Constraints

- Time only through `clock.Clock`; tests use `clock.Fake`; no sleeps in Go or vitest. e2e waits on conditions with a timeout.
- Error bodies are fixed sentences per code (`internal/api/errors.go`, ADR-0006). New codes: `send_at_invalid` (400), `send_at_in_past` (422), `send_at_too_far` (422), `cancel_too_late` (409).
- API takes and returns RFC 3339; offsets are accepted and normalised to UTC; a value without an offset is `send_at_invalid`. Stored as `timestamptz`, truncated to microseconds before validation.
- No `send_at` means today's behaviour exactly (`next_attempt_at = now`). Existing tests stay green unchanged.
- Consent is checked again at send time (rule 5); `UNIQUE(campaign_id,user_id,channel)` and the idempotency key are untouched.
- Last migration is 0007; this one is `0008_scheduling.sql`. Go tests: `go test ./... -count=1 -race`, real Postgres via `testdb`.
- Commits: Conventional, atomic, build green each time, `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. No push, no merge.

## Review Focus

Inputs the brief implies but no single task would otherwise cover; each has a named test in the owning task.

1. `send_at` spelled with a non-UTC offset, fractional seconds, no offset, or `null` (Task 5).
2. Browser local time in a DST gap or overlap, and a zone with a half-hour offset (Task 6).
3. Approve retried after the scheduled time has passed (Task 2).
4. Scheduled campaign with zero messages must not complete early (Task 3).
5. Cancel racing the first claim, and a crash between "status cancelled" and "rows skipped" (Task 3, 4).
6. Server down past `send_at`, then restart: all sent once, none twice (Task 4).

## File Structure

- Create `backend/migrations/0008_scheduling.sql`; `backend/internal/campaign/{schedule.go,schedule_test.go,cancel.go,cancel_test.go}`; `backend/internal/queue/cancel.go` (+test); `backend/internal/dispatch/schedule_test.go`; `backend/internal/api/schedule_test.go`; `frontend/src/lib/schedule.ts` (+test); `docs/adr/0012-scheduled-sending.md`.
- Modify `campaign/{status,approve,service,list,progress}.go`, `queue/queue.go` (Sweep), `dispatch/dispatch.go` (RunOnce), `metrics/metrics.go`, `api/{errors,handlers,events,list,api}.go`, frontend `api/{types,client}.ts`, `stores/{campaign,live}.ts`, `components/{ApproveBar,LivePanel}.vue`, `views/Campaigns.vue`, `lib/status.ts`, `scripts/e2e-smoke.sh`, `DECISIONS.md`, `README.md`, `ai-sessions/README.md`.

---

### Task 1: Migration, send_at rules and the cancel edge

**Files:** Create `backend/migrations/0008_scheduling.sql`, `backend/internal/campaign/schedule.go`, `schedule_test.go`. Modify `campaign/status.go`, `status_test.go`.

**Interfaces:**
- Produces: `const MaxScheduleHorizon = 30 * 24 * time.Hour`, `const PastTolerance = time.Minute`; `var ErrSendAtPast, ErrSendAtTooFar error`; `func ValidateSendAt(now, sendAt time.Time) (time.Time, error)` returns `sendAt` in UTC truncated to microseconds, or one of the two errors; `StatusApproved -> StatusCancelled` allowed by `CanTransition`.
- Migration: `ALTER TABLE campaigns ADD COLUMN send_at timestamptz, ADD COLUMN cancelled_at timestamptz;`

- [ ] **Step 1: Write failing tests** in `schedule_test.go`: `TestValidateSendAt_Bounds` (table, `now` fixed): `now-60s` ok; `now-60s-1µs` → `ErrSendAtPast`; `now` ok; `now+30d` ok; `now+30d+1µs` → `ErrSendAtTooFar`; a `+03:00` input returns the same instant in UTC; nanoseconds are truncated to µs before comparing (`now-60s-500ns` is accepted). In `status_test.go`: `approved -> cancelled` allowed; `draft`, `sending`, `completed`, `cancelled -> cancelled` refused; nothing leaves `cancelled`.
- [ ] **Step 2: Run, expect RED** (`undefined: ValidateSendAt`, edge refused): `go test ./internal/campaign -run 'ValidateSendAt|Transition' -count=1 2>&1 | tail -30`.
- [ ] **Step 3: Implement** `schedule.go`, the `allowed[StatusApproved]` edge (update the comment above it), and the migration.
- [ ] **Step 4: Run, expect PASS**; the migration test in `store`/`testdb` (applies all migrations) passes.
- [ ] **Step 5: Commit** `feat(store): add send_at and cancelled_at, the cancel edge and send_at bounds` (ADR-0012 referenced in the body once written; the ADR lands in Task 9).

### Task 2: Approve with a send time; Get and list expose it

**Files:** Modify `campaign/approve.go`, `service.go` (Get, `ApprovalInfo`, `Campaign`), `list.go`. Test: `campaign/schedule_test.go` (approve cases).

**Interfaces:**
- Consumes: `ValidateSendAt`.
- Produces: `ApproveOptions.SendAt *time.Time`; `ApprovalInfo.SendAt *time.Time`; `Campaign.CancelledAt *time.Time`; `ListItem.SendAt *time.Time`. `enqueue`'s time argument becomes `at` (= `send_at` or now).

- [ ] **Step 1: Failing tests** (real Postgres, fake clock): `TestApprove_WithSendAt_QueuesRowsForThatTime` (every row `next_attempt_at == send_at`, `campaigns.send_at` stored, status `approved`); `TestApprove_NoSendAt_UnchangedNow` (rows at clock now, `send_at` null); `TestApprove_SendAtOutOfBounds_ChangesNothing` (past and too far: error, status still `draft`, zero rows); `TestApprove_ReplayAfterDue_ReturnsStored` (approve, advance past `send_at` plus tolerance, approve again with the same and with a different `send_at`: 200-equivalent, stored `send_at` returned, no second batch of rows); `TestApprove_SendAtCountsFrozenAudience` (user added after approval is not queued).
- [ ] **Step 2: Run, expect RED.**
- [ ] **Step 3: Implement.** Validate only in the `StatusDraft` branch, before enqueue, with `s.d.Clock.Now()`. Write `send_at` in the same `UPDATE ... WHERE status='draft'`. Read `send_at`, `cancelled_at` in `Get`.
- [ ] **Step 4: Run, expect PASS**, plus the whole `campaign` package.
- [ ] **Step 5: Commit** `feat(campaign): approve with a send time`.

### Task 3: Cancel, sweep guard, progress

**Files:** Create `campaign/cancel.go`, `queue/cancel.go`; tests `campaign/cancel_test.go`, `queue/cancel_test.go`. Modify `queue/queue.go` (Sweep), `campaign/progress.go`.

**Interfaces:**
- Produces: `func (s *Service) Cancel(ctx, id string) (Campaign, error)`; `var ErrCancelTooLate`; `func (q *Queue) SkipCancelled(ctx) (int, error)` skips every `queued` row of a `cancelled` campaign with `last_error = 'campaign cancelled'`, idempotent; `func (q *Queue) Cancelled(ctx, campaignID string) (bool, error)`.
- Cancel semantics: transaction 1 locks the campaign row (`loadHead(..., true)`); `approved` → set `cancelled`, `cancelled_at = now`; `cancelled` → return as is; `sending|completed` → `ErrCancelTooLate`; `draft` → `ErrInvalidState`. Commit. Then `SkipCancelled` in a **separate** statement. One transaction would deadlock with a claim: the claim holds message locks and wants the campaign row for its flip, cancel would hold the campaign row and want the message rows. If the process dies between the two steps, the dispatcher's sweep tick runs `SkipCancelled` again (Task 4), and the send-time check keeps those rows from being sent meanwhile.
- Sweep: add `AND (c.send_at IS NULL OR c.send_at <= $1)` with `q.clk.Now()`.
- Progress: no all-skipped warning when status is `cancelled`.

- [ ] **Step 1: Failing tests:** `TestCancel_Scheduled_SkipsEveryQueuedRow` (status `cancelled`, `cancelled_at` set, zero `queued` rows, N rows `skipped` with the reason, `UNIQUE` rows still present, no `message_attempts`); `TestCancel_TwiceIsIdempotent` and `TestCancel_Concurrent` (two goroutines, both succeed, rows skipped exactly once); `TestCancel_AfterFirstClaim_TooLate` (one `queue.Claim`, then cancel: `ErrCancelTooLate`, nothing changed); `TestCancel_Completed_TooLate`; `TestCancel_Draft_InvalidState`; `TestApproveAndCancel_Concurrent` (loop 50 times with goroutines in both orders; every outcome is either `approved` with all rows queued or `cancelled` with no queued row, never a mix); `TestCancelCrashBetweenSteps_SweepHeals` (set status `cancelled` directly, leave rows queued, run `SkipCancelled`, rows skipped, second run returns 0); `TestSweep_ScheduledEmptyCampaign_NotCompletedBeforeSendAt` (zero rows, `send_at` in future: stays `approved`; clock to `send_at`: completes); `TestSweep_ScheduledWithRows_StaysOpen`; `TestProgress_Cancelled_NoAllSkippedWarning`; `TestProgress_ScheduledCampaign_NoWarning`.
- [ ] **Step 2: Run, expect RED** with output.
- [ ] **Step 3: Implement** per the semantics above.
- [ ] **Step 4: Run `-race -count=1`, expect PASS.**
- [ ] **Step 5: Commit** `feat(queue): cancel a campaign before sending starts` (two commits if the sweep guard reads cleaner alone: `fix(queue): do not complete a scheduled campaign before its time`).

### Task 4: Dispatcher honours the schedule, cancellation and restarts

**Files:** Modify `dispatch/dispatch.go` (`RunOnce`, the sweep tick also calls `SkipCancelled`). Test: `dispatch/schedule_test.go`.

**Interfaces:** Consumes `Queue.Cancelled`, `Queue.SkipCancelled`. In `RunOnce`, after the claim and before the consent check: if the campaign is cancelled, record `queue.Result{Status: StatusSkipped, Outcome: "skipped", Error: "campaign cancelled"}` and return without a token or a send. Consent stays as is.

- [ ] **Step 1: Failing tests** (fake clock, counting sender, real Postgres):
  - `TestScheduled_NothingSentBeforeDue`: approve at T with `send_at` T+1h; drain at T, T+59m59s: zero sends, rows `queued`, campaign `approved`.
  - `TestScheduled_SentAfterDue`: advance to T+1h; drain; all sent once, campaign `sending` then `completed` after sweep; sent keys unique.
  - `TestScheduled_ConsentRevokedAfterApproval_Skipped`: revoke one user's SMS consent after approval; at due time that row is `skipped` ("consent revoked before send"), others sent, sender never saw it.
  - `TestScheduled_CancelThenDrain_SendsNothing`: cancel, advance past due, drain: sender calls 0; rows `skipped`.
  - `TestScheduled_CancelledButRowsStillQueued_NotSent` (crash-between-steps and claim-after-cancel race): set status `cancelled` by SQL, leave rows queued, advance, drain: zero sends, each claimed row recorded `skipped`. This is the named test for the send-time check.
  - `TestScheduled_RestartBeforeDue`: build a second `Queue`/`Dispatcher` over the same pool after approval, drain at T: nothing; at due: all sent once.
  - `TestScheduled_ServerDownPastDue_SendsOnceEach`: clock set to `send_at + 2h` before the first dispatcher exists: sends equal rows, `keys == calls`, no duplicates; running the drain again sends nothing more.
  - `TestScheduled_TwoCampaignsDueTogether_RateLimited`: both due at one instant, the limiter still spaces sends (existing limiter fake).
  - Resend/gate: `TestResend_ScheduledAndCancelled_Refused` in `campaign/retry_gate_test.go` (409 `ErrInvalidState`, `retry_rounds` unchanged, no row changed).
- [ ] **Step 2: Run, expect RED.** (the first, second, restart and rate tests may already be green: record that honestly in the output; they pin behaviour that exists. The cancelled, still-queued test must be RED.)
- [ ] **Step 3: Implement** the check and the extra call in the sweep tick.
- [ ] **Step 4: Run `go test ./internal/... -count=1 -race`, expect PASS.**
- [ ] **Step 5: Commit** `feat(dispatch): skip messages of a cancelled campaign at send time` and `test(dispatch): pin scheduled delivery, restart and late-start behaviour`.

### Task 5: API, metrics, SSE

**Files:** Modify `api/{errors,handlers,events,list,api}.go`, `metrics/metrics.go`. Tests: `api/schedule_test.go`, `metrics/metrics_test.go`.

**Interfaces:**
- `POST /campaigns/{id}/approve` body gains `"send_at": "<RFC 3339>"` (absent or `null` means now). `approvalDTO` gains `send_at` (RFC 3339 UTC, `null` when none); `campaignDTO` gains `cancelled_at`; list items gain `send_at`.
- `POST /campaigns/{id}/cancel` (no body needed; JSON content type enforced like `retry-failed` for CORS) → 200 `campaignDTO`.
- `problem()` maps `ErrSendAtPast`→422 `send_at_in_past`, `ErrSendAtTooFar`→422 `send_at_too_far`, `ErrCancelTooLate`→409 `cancel_too_late`; unparsable or offset-less `send_at` → 400 `send_at_invalid`. Fixed sentences, e.g. `cancel_too_late`: "Sending has already started, so this campaign can no longer be cancelled."
- `events`: close the stream after a `cancelled` snapshot, like `completed`.
- Metrics: `allSkipped` query excludes `cancelled`.

- [ ] **Step 1: Failing tests:** approve with `+03:00`, `Z`, fractional seconds → stored UTC instant equal; no offset, `"tomorrow"`, `""`, number → 400 `send_at_invalid`, campaign still `draft`; boundary values through the API (fixed clock: `now-60s` 200, one µs earlier 422 `send_at_in_past`, `now+30d` 200, one µs later 422 `send_at_too_far`); response `approval.send_at` is UTC `Z`; cancel 200 / twice 200 / after first claim 409 `cancel_too_late` with exact sentence / unknown id 404 / draft 409 `invalid_state`; error bodies contain no input echo (`TestNoLeak` style with a hostile `send_at`); SSE closes after a cancelled snapshot (`events_test`); `TestMetrics_QueueDepthIgnoresScheduled` (rows with future `next_attempt_at`: `composer_queue_depth 0`, `composer_messages{status="queued"}` N; clock to due: depth N); `TestMetrics_CancelledNotAllSkipped`; `composer_campaigns{status="cancelled"}` counts.
- [ ] **Step 2: Run, expect RED.**
- [ ] **Step 3: Implement.** Parse with `time.Parse(time.RFC3339Nano, s)` and refuse anything it refuses.
- [ ] **Step 4: Run `go test ./... -count=1 -race 2>&1 | tail -30`, expect PASS.**
- [ ] **Step 5: Commit** `feat(api): schedule on approve and cancel endpoint`.

### Task 6: Frontend: time picker and UTC conversion

**Files:** Create `frontend/src/lib/schedule.ts` (+`schedule.test.ts`). Modify `api/types.ts` (`Approval.send_at: string | null`, `Campaign.cancelled_at`, `ListItem.send_at`), `api/client.ts` (`approve(id, revision, sendAt?)`, `cancel(id)`), `stores/campaign.ts`, `components/ApproveBar.vue`, `flow/machine.ts`, `api/errors.ts` (new messages), `lib/status.ts`.

**Interfaces:**
- `localInputToUtc(value: string): string | null`: `datetime-local` value (`YYYY-MM-DDTHH:mm`) read in the browser's zone, returns `toISOString()` (UTC, `Z`), `null` for an invalid value.
- `describeLocal(utcIso: string): { local: string; zone: string; offset: string; utc: string }` using `Intl.DateTimeFormat().resolvedOptions().timeZone` and the offset at that instant, e.g. `14 Dec 2026, 14:30`, `Europe/Istanbul`, `UTC+03:00`, `11:30 UTC`.
- `scheduleBounds(now: Date): { min: string; max: string }` for the input's `min`/`max` (same 60 s / 30 days as the server, which stays the authority).
- `ApproveBar` gets a "Send now / Schedule" radio and a `datetime-local` input, shows the resolved local time, zone and UTC beneath it, and `canApprove` closes with a reason when the picked time is invalid or outside the bounds. `approve` emits `{ sendAt: string | null }`.

- [ ] **Step 1: Failing tests (vitest).** `schedule.test.ts` sets `process.env.TZ` per case: `Europe/Istanbul` (`2026-12-14T14:30` → `2026-12-14T11:30:00.000Z`), `Asia/Kolkata` (half-hour offset), `America/New_York` spring-forward gap (`2026-03-08T02:30` resolves forward, and the resolved time is the one displayed, never silently different) and autumn overlap (first occurrence, stated); `describeLocal` shows the zone name and offset; bounds at the boundary minute. Component tests: default is "Send now" and the request carries no `send_at` (today's behaviour); choosing Schedule shows the local time, zone and UTC text; a past or too-far value closes Approve with the reason text; error codes `send_at_in_past`, `send_at_too_far`, `send_at_invalid` render their fixed sentences and keep the editor state; axe passes in both modes; the input has an associated label and the zone text is linked by `aria-describedby`.
- [ ] **Step 2: Run `cd frontend && npx vitest run src/lib/schedule.test.ts src/components 2>&1 | tail -30`, expect RED.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run, expect PASS; `npm run typecheck` and `npm run build` clean.**
- [ ] **Step 5: Commit** `feat(web): choose a send time when approving`.

### Task 7: Frontend: scheduled state, cancel flow, live view

**Files:** Modify `components/LivePanel.vue`, `views/Campaign.vue`, `views/Campaigns.vue`, `stores/live.ts`, `lib/status.ts`. Tests beside each (`LivePanel.test.ts`, `live.test.ts`, `Campaigns.test.ts`, `views.test.ts`).

**Behaviour:** an `approved` campaign with `approval.send_at` shows "Scheduled for <local time> (<zone>)" with the UTC time, queued counts, and a Cancel button. Cancel is a two-step inline confirm (no browser dialog), disabled while the request runs. On 409 `cancel_too_late` it shows the fixed sentence and re-reads the campaign. A `cancelled` campaign shows "Cancelled. Nothing was sent." with the skipped count. The live store treats `cancelled` as terminal (closes the EventSource, no reconnect). The list row shows the scheduled time.

- [ ] **Step 1: Failing tests:** scheduled render (zone text, queued N, Cancel present); cancel confirm → `POST …/cancel` once, state becomes cancelled, live source closed, announcement via `stores/announce`; double click sends one request; 409 path shows the sentence and refetches; `cancelled` snapshot closes the source and never reconnects (`live.test.ts`); list row text; axe on scheduled, confirming, cancelled and error states; a campaign past its `send_at` but still `approved` reads "Waiting to start", not "Scheduled".
- [ ] **Step 2: Run, expect RED. Step 3: Implement. Step 4: `make test`-equivalent frontend run, expect PASS.**
- [ ] **Step 5: Commit** `feat(web): show a scheduled campaign and let it be cancelled`.

### Task 8: e2e

**Files:** Modify `scripts/e2e-smoke.sh`.

- [ ] **Step 1:** Add a scheduling section after the resend section, using the script's existing helpers and a condition-wait loop with a deadline (no fixed sleeps): create and approve a second campaign with `send_at = now + 10 s` (computed with `date -u`, passed as RFC 3339); assert immediately that `approval.send_at` echoes it, status `approved`, `sent` = 0 in the progress snapshot; wait (poll, 40 s deadline) until status is `completed`; assert every message `sent`, and that no message's `sent_at` is earlier than `send_at` (read from the API or `psql` if the script already uses it). Cancel path: approve a third campaign with `send_at = now + 1 h`, `POST /cancel` → 200 `cancelled`, again → 200, progress shows `queued` 0 and `skipped` N, then `POST /cancel` on the completed campaign → 409 `cancel_too_late`. If the stack's clock or `date` cannot produce the time (BSD vs GNU `date`), print `SKIPPED: <why>` and keep the other steps.
- [ ] **Step 2: Run `make up` (if not up) and `make e2e`, expect the new steps to pass; paste the tail.**
- [ ] **Step 3: Commit** `test(api): e2e for scheduled sending and cancel`.

### Task 9: Docs

- [ ] **ADR-0012** (`docs/adr/0012-scheduled-sending.md`): Context; Decisions D1 state (`approved`+`send_at`), D2 `next_attempt_at` at approval and audience frozen, D3 bounds with reasons, D4 cancel edge, two-step cancel and why one transaction deadlocks, send-time check, D5 cancelled rows `skipped`, D6 UTC contract and browser zone, D7 replay and idempotent cancel, D8 late start after an outage. Rejected alternatives: computing the audience at send time (consent and size surprise, no review of who gets it, a segment query at the dispatcher); a separate scheduler table or cron process (second source of truth, claim already is the scheduler); a `scheduled` enum value; server-side or user-profile time zone (the marketer's browser is the only zone that is known to be right; a server zone is wrong for anyone elsewhere); storing local time; hard-deleting rows on cancel; cancelling after sending started (partial sends; would need per-row cancellation semantics); a staleness cutoff.
- [ ] `DECISIONS.md` row for 0012 (with the Rejected column); ADR-0006 gets a one-line "Updated in 0012" pointer; ADR-0007 notes the sweep guard and the send-time cancel check.
- [ ] `README.md`: architecture section (scheduling path, status map with `approved -> cancelled`), the API list, known limits (late send after an outage, single dispatcher, no staleness cutoff, 30-day horizon, 60 s tolerance), remove "Scheduled sending" from "With more time" and renumber.
- [ ] `ai-sessions/README.md` row for `13-phase-13-scheduling.md` (what was proposed, how verified, changed, rejected). Leave the export for the owner.
- [ ] `make scrub-sessions` clean. **Commit** `docs(docs): ADR-0012 and Phase 13 documentation`.

### Task 10: Proofs, review, checks

- [ ] **Mutation proofs, one at a time, each reverted after:** (a) drop `next_attempt_at = send_at` (use now) → `TestScheduled_NothingSentBeforeDue` and the approve test fail; (b) drop the due filter in `claimSQL` → same tests fail; (c) drop the `status = 'approved'` condition in cancel → `TestCancel_AfterFirstClaim_TooLate`, `TestApproveAndCancel_Concurrent` fail; (d) drop the send-time cancelled check → `TestScheduled_CancelledButRowsStillQueued_NotSent` fails; (e) drop the consent check → `TestScheduled_ConsentRevokedAfterApproval_Skipped` fails; (f) drop the sweep guard → `TestSweep_ScheduledEmptyCampaign_NotCompletedBeforeSendAt` fails; (g) validate `send_at` on replay → `TestApprove_ReplayAfterDue_ReturnsStored` fails. Record each failing test name in the report. Nothing from this step is committed.
- [ ] `go test ./... -count=1 -race`, frontend tests, `make test` exit 0; `make scrub-sessions`; `make up` + `make e2e`.
- [ ] Fresh reviewer on the strongest model over `612bbc1..HEAD`; for each Critical or Important, a RED test first, then the fix, then a `fix(...)` commit. Minors listed as deferred.
- [ ] **Browser check** (Chrome, real stack): time picker, zone line, past value blocked, schedule 2 minutes ahead and watch the live view flip, cancel a scheduled one, and the 409 path (cancel after start, by racing a short schedule). Report what was done and what was not; anything not done is written as "not done".
- [ ] Final report: commit list, test output tails, reviewer findings, deferred minors, honest notes.

## Self-review

- **Coverage:** owner decisions 1-3 are Tasks 2, 3/4/5, 5/6; every "verify" item has a row in the evidence table and a test; bounds Task 1/5; every named test requirement maps: before-due (4), after-due (4), consent (4), cancel (3,4), 409 (3,5), concurrency and double cancel (3), bounds (1,5), UTC and zone (5,6), metrics (5), restart (4), frontend and axe (6,7), e2e (8), mutations (10).
- **Types:** `SendAt *time.Time` everywhere in Go; `string | null` (RFC 3339 UTC) on the wire and in TypeScript; `ValidateSendAt` returns the normalised time that `Approve` stores.
- **Known cost:** one extra indexed read per sent message for the cancelled check (next to the consent read), at 10 sends per second per channel. Acceptable; folding both into one query is a possible later cleanup.
