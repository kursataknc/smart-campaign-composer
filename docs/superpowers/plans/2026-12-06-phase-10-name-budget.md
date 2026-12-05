# max_first_name_runes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (Native) to implement this plan task-by-task.

**Goal:** The browser counter counts `{{first_name}}` with the same number approval validates with.

**Architecture:** Expose the already stored per-revision value (`campaign_contents.validation.max_first_name_runes`, loaded as `campaign.ContentView.MaxFirstNameRunes`) in `contentDTO`. The frontend parses it, applies the fallback floor in one helper and uses it everywhere the counter's verdict matters. No new query, migration, nginx or domain change.

**Tech Stack:** Go (`internal/api`, `internal/campaign` tests, real Postgres), Vue 3 + TypeScript + vitest.

**Spec:** roadmap "Faz 10" (owner's plan file) and `docs/adr/0008-frontend-proxy-and-flow.md` D4.

## Design decision (owner approved)

The number lives on **content**, not on the segment (D4 said "segment response"). `Approve` does not query names: it re-validates with the value stored on the revision. So `content.max_first_name_runes` is exactly approval's number, and it reaches the SSE `final`, `PUT`, `GET` and approve responses through one DTO.

Rejected: a live value on `segment` (a number approval never uses; two audience queries on every `Get`). Both fields (two numbers for one counter).

**Accepted gap:** `PUT` validates against *today's* audience. If a longer name joins after the revision was saved, the counter still shows the stored number (also after reload), and Save answers 422 `content_over_limit`. If the longest name leaves, the counter warns although `PUT` would accept the text.

**Owner's change:** Save is never stricter than the server. It closes (with `aria-invalid`) only when a text is over its limit with the fallback length 10. A text that fits at 10 but not with the stored number gets a visible warning, "may not fit the longest name"; Save stays open and the server decides, its 422 shown inline. Approve is unchanged.

## Global Constraints

- Only the number reaches the browser; no name in any response.
- The server stays authoritative; limits unchanged (SMS 160, subject 80, body 5000 code points); nothing truncates.
- Effective length = `max(10, max_first_name_runes)`; a missing, non-integer or negative field is 0. 10 is `FIRST_NAME_FALLBACK_RUNES` (`Müşterimiz`).
- Tests need no API key or network; real Postgres; `-count=1 -race`; each new test shown RED first.
- Code, comments, commits, docs in English. Stage explicit paths. No push or merge without the owner.
- Do not touch `../insiderone` or its containers; no `make down`, no `down -v`; no hardcoded ports.
- `make test-proxy` is not needed (no nginx change), so there is no port clash with Phase 9.

## Review Focus

1. A longer name joins after the revision was saved: `GET` keeps the stored number, `PUT` refuses, `PUT` of fitting text returns the new number (Task 1).
2. Empty audience (stored 0) and a missing field: counted as 10, never 0 (Task 2).
3. Counter, `aria-invalid` and the Save button agree on the two verdicts, "over" (blocks) and "may not fit" (warns) (Task 3).
4. A new revision with a different number (save, regenerate, reload) updates the counter without a remount (Task 3).
5. No first name appears in any response body (Task 1).

---

### Task 1: API exposes the number

**Files:**
- Modify: `backend/internal/api/handlers.go` (`contentDTO`, `toContentDTO`)
- Test: `backend/internal/api/api_test.go`, `backend/internal/campaign/content_test.go`

**Interfaces:**
- Produces: JSON `content.max_first_name_runes: int` (always present, `0` when nobody is reachable).

- [ ] **Step 1: Failing API test** `TestContent_CarriesNameBudgetNotNames`: add a consented user in the audience whose first name is `"Zq" + strings.Repeat("w", 23)` (25 runes). `PUT` content, then `GET`; stream a revision (SSE `final`); approve. In each: `max_first_name_runes == 25`, and the raw body does not contain the name.
- [ ] **Step 2: Failing API test** `TestContent_EmptyAudienceNameBudgetIsZero`: rule matches nobody, `PUT` returns the field present and `== 0`.
- [ ] **Step 3: Pinning test (passes already; labelled as such)** `TestNameBudget_AudienceChangesAfterRevision` in `campaign`: save with short names (budget 6); add a 70-rune user; `Get` still reports 6; `EditContent` of 106 `x` + `{{first_name}}` gives `content.ErrOverLimit`; a short edit returns 70 and `Get` reports 70; then delete that user: `Get` still reports 70, and the 106-`x` text is accepted and returns 6. The approval-time case is already pinned by `TestApprove_LongNameAfterValidation`. Prove it can fail by temporarily making `loadLatestContent` ignore the stored value.
- [ ] **Step 4:** `docker compose --profile test up -d --wait postgres-test`, then `make test-backend`. Expected: Steps 1-2 FAIL on the missing field.
- [ ] **Step 5:** Add `MaxFirstNameRunes int \`json:"max_first_name_runes"\`` to `contentDTO`; switch `toContentDTO` to keyed fields.
- [ ] **Step 6:** `make test-backend`. Expected: PASS.
- [ ] **Step 7: Commit** `feat(api): report each revision's first-name budget`

### Task 2: Frontend types, parser and estimate

**Files:**
- Modify: `frontend/src/api/types.ts`, `frontend/src/api/client.ts:22-27`, `frontend/src/lib/template.ts`, `frontend/src/test/fakes.ts` (default `0`)
- Test: `frontend/src/api/client.test.ts`, `frontend/src/lib/template.test.ts`

**Interfaces:**
- Consumes: Task 1's JSON field.
- Produces: `Content.max_first_name_runes: number`; `nameRunes(max: number | undefined): number`; `estimateRunes(s: string, names: number): number`; `checkEstimate(text: string, limit: number, names: number): LimitCheck`. `names` is required, so `vue-tsc` finds every caller.

- [ ] **Step 1: Failing tests.** `nameRunes`: `0→10`, `undefined→10`, `-3→10`, `2.5→10`, `7→10`, `25→25`. `estimateRunes('{{first_name}} {{ first_name }}', 25) === 51`. Parser: SSE `final` keeps `max_first_name_runes: 25`; absent or `"25"` becomes `0` and the event is still accepted. Also check the `GET` path keeps it.
- [ ] **Step 2:** `cd frontend && npm test`. Expected: FAIL.
- [ ] **Step 3:** Implement; replace the comment above `FIRST_NAME_FALLBACK_RUNES` (it says the browser cannot know the longest name). `GET`/`PUT` bodies are not rebuilt by the client, which is why `nameRunes` also tolerates `undefined`.
- [ ] **Step 4:** `npm test` passes. Commit together with Task 3 (the signature change breaks callers, and the build is never left broken).

### Task 3: Counter, Save gate and hint text

**Files:**
- Modify: `frontend/src/components/Counter.vue` (required prop `names: number`), `frontend/src/components/ContentStep.vue`
- Test: `frontend/src/components/ContentStep.test.ts`

**Interfaces:**
- Consumes: `nameRunes`, `checkEstimate` from Task 2.

- [ ] **Step 1: Failing component tests.**
  - Longest name left (budget 20, text `'x'.repeat(145) + '{{first_name}}'`): `sms-count` is `165 / 160 — may not fit the longest name`, `data-state="warn"`, `aria-invalid="false"`, Save enabled; the server accepts and the returned revision's budget updates the counter without a remount.
  - Longer name joined (budget 0, same text): `155 / 160`, no warning; `editContent` rejects with `content_over_limit`; the message shows inline and the typed text stays.
  - Field missing: counted as 10, no warning.
  - Over even at 10 (`'x'.repeat(151) + '{{first_name}}'`, budget 20): `data-state="over"`, `171 / 160 — 11 over the limit`, `aria-invalid="true"`, Save disabled.
  - Subject (80) and body (5000) give the same two verdicts.
  - Hint text contains `counted as 20 characters`; Approve stays enabled on an unedited warned revision.
- [ ] **Step 2:** `npm test`. Expected: FAIL.
- [ ] **Step 3:** One `const names = computed(() => nameRunes(content.value?.max_first_name_runes))` feeds the three counters (state `ok` / `warn` / `over`). `overLimit` and the three `aria-invalid` use `FIRST_NAME_FALLBACK_RUNES`. Hint copy:

  > Limits count characters (Unicode code points). `{{first_name}}` is counted as {{ names }} characters: the longest first name in your audience when this version was saved (at least 10). The server has the last word: it checks a change against today's audience, and skips anyone whose name no longer fits at approval.

- [ ] **Step 4:** `make test-frontend` and `cd frontend && npm run build` pass.
- [ ] **Step 5: Commit** `feat(web): count {{first_name}} with the server's name budget`

### Task 4: Docs

**Files:**
- Modify: `docs/adr/0008-frontend-proxy-and-flow.md`, `README.md`, `DECISIONS.md`, `ai-sessions/README.md`

- [ ] ADR-0008: add `## Updated (2026-12-06)`: D4's estimate now uses `content.max_first_name_runes`; why content and not segment (correcting D4's "segment response"); Save blocks only at the floor and otherwise warns; the accepted gap; G4 resolved. The old D4 text stays as history.
- [ ] README: line 171 sentence rewritten; remove "With more time" item 5 and renumber; add the accepted gap to "Known limits" in one line (the old limit itself is not listed there today).
- [ ] DECISIONS: one line with the rejected alternatives.
- [ ] `ai-sessions/README.md`: row `10-phase-10-name-budget.md`, filled with what was actually verified. The export is the owner's.
- [ ] `make scrub-sessions`, then commit `docs: record the first-name budget (ADR-0008 update)`.

### Task 5: Verification and review

- [ ] `make test` (script, backend `-count=1 -race`, frontend).
- [ ] Mutations, each must turn a named test red, then be reverted: DTO drops the field; parser drops it; floor removed from `nameRunes`; `overLimit` uses the stored number (Save stricter than the server); one `aria-invalid` uses the stored number; the warning state is removed.
- [ ] Fresh whole-branch reviewer on the most capable model; each finding gets a RED test first.
- [ ] Stop test Postgres: `docker compose --profile test stop postgres-test`.
- [ ] Tell the owner the branch is ready to merge. Before merging: merge `main` into the branch (not rebase), rerun tests. Expect conflicts with Phase 9 in frontend error messages, README ("With more time" numbering) and DECISIONS.

`make e2e` needs the stack up on this worktree's ports; run it only if the owner wants it (no assertion is added to the script).
