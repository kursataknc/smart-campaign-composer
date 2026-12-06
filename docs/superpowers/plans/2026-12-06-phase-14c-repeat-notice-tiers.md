# Phase 14c: Repeat notice in two tiers, and the 14b review fixes

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (Native) to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax.

**Goal:** The review step also tells the marketer when people in the audience already have a *different* message from another campaign (a real model rewrites the copy every time, so the exact-text notice rarely fires), and the seven findings of the independent 14b review are fixed.

**Architecture:** One query per channel returns each recipient with two facts: has a counting row from another campaign (any text), and does that row carry the same rendered text. `RepeatNotice` gains a `Contacted*` tier (superset of the exact tier). The component shows the strong exact-text warning as today and, only when it adds people, a muted second line. Nothing blocks approval.

**Tech Stack:** Go 1.27 + pgx + real Postgres tests, Vue 3 + vitest, Playwright, ADR-0013.

**Spec:** `docs/adr/0013-repeat-notice.md` (this phase adds "Updated" to it), review report of 2026-12-06 (findings 1 to 7, quoted in the tasks).

## Global Constraints
- Branch `feat/phase-14c-repeat-tiers` from `main`. Conversation Turkish; code, commits, docs English. Conventional Commits, scopes `campaign|api|web|docs`, stage explicit paths, trailer `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. Allowed types only (no `perf`).
- TDD: RED output shown first. Always `-count=1 -race`. No test needs a key or network. Real Postgres.
- Never blocks: nothing here may feed `canApprove` or the approve path. The response stays counts only (no contact data).
- Counting rules are ADR-0013 D3, unchanged: `queued`/`sending` always; `sent` within `RepeatWindow` (24 h); `failed` only with an ambiguous attempt in the window; `skipped` never. The 24 h window is kept for the new tier (one window, one explanation).
- Never `make down` on the dev stack. E2E only through `make e2e-browser`.
- JSON of `/repeats` keeps `revision, sms, email, total` (exact text) and adds `contacted_sms, contacted_email, contacted_total`. Invariant: `contacted_x >= x`.

## Review Focus
- Recipient over a limit is in neither tier (matches Approve, never queued). Test in Task 1.
- Cancelled campaign between the two cancel steps (rows still `queued`) must not count. Test in Task 1.
- A person with an exact match on SMS and only a different text on email: counted once in `contacted_total`, SMS exact, email not exact. Test in Task 1.
- Screen reader hears the notice when it arrives; failed-ambiguous wording; stale text while editing. Tests in Task 2.

---

### Task 1: Backend, two tiers plus findings 4 and 5

**Files:**
- Modify: `backend/internal/campaign/repeats.go`, `backend/internal/api/repeats.go`
- Test: `backend/internal/campaign/repeats_test.go`, `backend/internal/api/repeats_test.go`

**Interfaces:**
- Produces: `RepeatNotice{Revision int; SMS, Email, Total int; ContactedSMS, ContactedEmail, ContactedTotal int}`; JSON keys `contacted_sms`, `contacted_email`, `contacted_total`.
- Consumes: `repeatEnv(t)`, `(*env).repeats`, `(*env).exec`, `(*env).attempt` from `repeats_test.go`.

- [ ] **Step 1: Write the failing tests** in `repeats_test.go` (names and assertions):
  - `TestRepeats_ContactedCountsADifferentTextToo`: `repeatEnv`, then `UPDATE messages SET rendered_body = rendered_body || '!' WHERE campaign_id = a` (all channels). Expect `SMS==0, Email==0, Total==0`, `ContactedSMS==2, ContactedEmail==1, ContactedTotal==2`.
  - `TestRepeats_ContactedIsASupersetAndCountsPeopleOnce`: change only the email body of campaign a (user 2 keeps an exact SMS match, email differs). Expect `SMS==2, Email==0, Total==2, ContactedSMS==2, ContactedEmail==1, ContactedTotal==2`.
  - `TestRepeats_ContactedFollowsTheSameRowRules`: reuse the window, skipped, scheduled-pending and ambiguous-failed setups of the existing tests and assert `Contacted*` equals the exact counts (their text is identical there), plus one case with a different text: 25 h old `sent` row gives `ContactedTotal==0`.
  - `TestRepeats_OverLimitRecipientsAreLeftOut` (finding 4): `addUser` with a `first_name` of 70 runes, SMS and email granted, cart event in the window, then `EditContent` with `strings.Repeat("x", 106)+"{{first_name}}"` ... the draft must be valid for the *stored* budget, so create the user after saving the revision (as `TestNameBudget_AudienceChangesAfterRevision` does). Expect that user in neither `Total` nor `ContactedTotal`, even with a campaign-a row for them inserted by `e.exec`.
  - `TestRepeats_CancelledCampaignRowsDoNotCountEvenBeforeTheyAreSkipped` (finding 5): `UPDATE campaigns SET status = 'cancelled' WHERE id = a` while its rows stay `queued`. Expect everything zero.
  - Edit the existing `TestRepeats_SkippedAndCancelledRowsAreNotRepeats` is unchanged (still passes).
  - In `api/repeats_test.go`: extend the key-count assertion to 7 keys and assert the three `contacted_*` values for a seeded case.

- [ ] **Step 2: Run to verify RED**
  Run: `cd backend && go test ./internal/campaign ./internal/api -run 'Repeats' -count=1 2>&1 | tail -30`
  Expected: compile failure on the new fields, then FAIL.

- [ ] **Step 3: Implement** in `repeats.go`. Split the counting predicate out of `repeatsSQL` into one constant used by both facts. Change the query to `SELECT t.user_id, EXISTS (<counting row with same body and subject>) AS same_text FROM unnest(...) AS t WHERE EXISTS (<counting row, any text>)`. The counting row joins `campaigns c ON c.id = m.campaign_id AND c.status <> 'cancelled'` (finding 5). Scan `(uid, same)`; per channel count `Contacted*` for every row and `SMS/Email` when `same`; `ContactedTotal` and `Total` are distinct-people sets. Keep `TestRepeats_LookupUsesTheUserChannelIndex` passing (it prepares the same SQL: update its argument list only if the placeholders change; keep them unchanged). Update the doc comment of `Repeats`.
  In `api/repeats.go` add the three JSON fields.

- [ ] **Step 4: Run to verify GREEN, then the whole package set**
  Run: `cd backend && go test ./... -count=1 -race 2>&1 | tail -30`
  Expected: all `ok`.

- [ ] **Step 5: Mutation proof** (show each survives-or-dies result): (a) drop the `c.status <> 'cancelled'` join; (b) make `ContactedTotal` count only exact rows; (c) skip the over-limit `continue`. Each must turn a named test red; restore after.

- [ ] **Step 6: Commit** `feat(campaign): count people with a different message from another campaign` (body: why exact-text is rare with a real model; cancelled rows; ADR-0013 reference). Stage the four files.

### Task 2: Frontend, tier line plus findings 1, 2, 3

**Files:**
- Modify: `frontend/src/api/types.ts`, `frontend/src/test/fakes.ts`, `frontend/src/components/RepeatNotice.vue`, `frontend/src/components/ContentStep.vue`
- Test: `frontend/src/components/RepeatNotice.test.ts`, `frontend/src/components/ContentStep.test.ts`

**Interfaces:**
- Consumes: `/repeats` JSON from Task 1. `RepeatNotice` type gains `contacted_sms: number; contacted_email: number; contacted_total: number` (same snake_case the existing fields use; check `types.ts` first).
- Produces: wrapper `<div role="status" data-test="repeat-region">` always mounted when the component is; strong notice `data-test="repeat-notice"` (unchanged id), muted line `data-test="repeat-contacted"`.

- [ ] **Step 1: Write the failing tests** in `RepeatNotice.test.ts`:
  - region exists with `role="status"` before the read resolves and after it fails (finding 1).
  - exact total 2, contacted total 3: strong notice shows "2 people already got or will get this exact text" and the muted line shows "3 people" with the SMS and email figures.
  - exact 0, contacted 2: no strong notice, muted line only; the muted line says a *different* message and never "exact".
  - contacted total equal to exact total: no muted line (it would repeat the strong one).
  - strong text contains "may have delivered" (finding 2).
  - both zero: region present, no notice, no line.
  In `ContentStep.test.ts`: with a notice returned, typing into the SMS textarea (dirty) removes the notice; saving or reverting brings it back (finding 3).

- [ ] **Step 2: Run to verify RED**
  Run: `cd frontend && npx vitest run src/components/RepeatNotice.test.ts src/components/ContentStep.test.ts 2>&1 | tail -30`

- [ ] **Step 3: Implement.** Types and fakes first (fake repeats gets the three fields, default 0). Component: wrap in the always-mounted `role="status"` div; strong text becomes "...sent it to them in the last 24 hours, may have delivered it, or has it queued (SMS: x, email: y)..."; muted `<p class="muted">` line: "N people in this audience also have a message from another campaign (sent in the last 24 hours, possibly delivered, or queued; SMS: x, email: y). It may be a different text." shown only when `contacted_total > total`. In `ContentStep.vue` add `&& !dirty` to the `v-if`.

- [ ] **Step 4: Run GREEN**
  Run: `cd frontend && npx vitest run 2>&1 | tail -15 && npx vue-tsc --noEmit 2>&1 | tail -5`
  Expected: all pass, no type errors.

- [ ] **Step 5: Mutation proof:** remove `role="status"`; show the line when equal; drop `!dirty`. Each turns a named test red.

- [ ] **Step 6: Commit** `fix(web): announce the repeat notice and describe failed rows` (findings 1 to 3) and `feat(web): show the contacted tier of the repeat notice` as two commits if the diff splits cleanly.

### Task 3: e2e, docs, fresh screenshots and demo

**Files:**
- Modify: `e2e/tests/repeat-notice.spec.ts`, `docs/adr/0013-repeat-notice.md`, `DECISIONS.md`, `README.md`, `ai-sessions/README.md`, `docs/screenshots/*`
- Replace: `docs/screenshots/demo.mp4`

- [ ] **Step 1: e2e scenario.** After an approved campaign, a second draft whose SMS is edited and saved through the UI: the strong notice disappears and the muted line stays (no counts asserted against shared state, only presence and the absence of the word "exact"). Keep axe in that test. Run: `make e2e-browser E2E_GREP=repeat`, then `E2E_REPEAT=3` for stability.
- [ ] **Step 2: ADR-0013 "Updated" block:** D1 becomes two tiers; D4 lists the new keys; Known limits rewrites the exact-text bullet (still true for tier 1, tier 2 covers the rewritten copy, the noise of legitimate multi-campaign sends is why tier 2 is muted); add finding 5 (cancelled rows excluded) to D3; alternatives rejected: brief similarity by embedding/LLM (nondeterministic, untestable), one strong warning for both (noise trains people to ignore it), a block. `DECISIONS.md` row updated. README: known limits, the guarantees row, `repeats` curl line. `ai-sessions/README.md`: a 14c row (proposal: widen the tier; what changed: two tiers instead of one wider check; verified how).
- [ ] **Step 3: Full gate:** `make test`, `make test-proxy`, `make e2e-browser`, `make scrub-sessions`; each shown.
- [ ] **Step 4: Screenshots and demo** from a separate compose project (not the dev stack): retake 03, 07 (notice, now with the muted line via an edited copy) and 08; re-record `demo.mp4` with the same flow plus the edited second campaign.
- [ ] **Step 5: Branch push, CI green, `merge --no-ff` from a message file, test on main, push main, CI green, delete branch.**

## Out of scope (stated, not done)
- Review items 6 (index test depends on the planner; no evidence of failure, noted in ADR known limits) and 7 (extra query parameter returns 400; strict by design, tested).
- A per-person frequency cap, a longer window, brief similarity.
