# Phase 5: Campaign API Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. The owner chose **Native** execution (`superpowers:executing-plans`) after approving this plan.

**Goal:** A marketer can `POST` a brief, see a validated audience with a size, stream SMS/email copy, edit it, and approve it. Approval writes rendered `messages` rows to the queue table in one transaction and never twice. Nothing is sent in this phase.

**Architecture:** `internal/campaign` is the domain service (state machine, audience, content revisions, approval) over a `pgxpool.Pool` and the existing `llm.Client`; it knows nothing about HTTP. `internal/api` is a thin `net/http` layer on top: strict JSON decoding, one error format, an SSE writer, and a mapping from domain/LLM errors to fixed `{code,message}` pairs, so no raw model text or internal error string can reach a client. `cmd/server` wires config, pool, `llm.New`, `clock.Real` and the router. Approval is a single transaction that locks the campaign row (`SELECT ... FOR UPDATE`), recomputes the audience from the stored rule, re-validates the stored content into a `content.Validated`, and inserts with `ON CONFLICT DO NOTHING`.

**Tech Stack:** Go 1.27, stdlib `net/http` `ServeMux` (method + `{id}` patterns), `pgx/v5`, existing `llm`, `content`, `segment`, `store`, `clock`. No new dependency.

**Spec:** `docs/superpowers/specs/2026-12-02-smart-campaign-composer-design.md` ("Request flow" 1-5, "Data model", "Testing", "Decisions left to the builder", "Known limitations"). Rules: `CLAUDE.md` hard rules 1-6. Earlier decisions: ADR-0001..0005, especially ADR-0005 "Contract for Phase 5" and "Known limits". Schema: `backend/migrations/0001_init.sql`, `0002_llm_calls_audit.sql`.

## Global Constraints
- English code, comments, commits. Conventional Commits, atomic, build never broken, scopes `api|campaign|store|docker|docs`. Each message ends with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`; stage explicit paths (never `git add -A`); announce each commit's purpose; no push; branch `feat/phase-5-campaign-api` from `main` (04529fb).
- Before every commit: the relevant tests with `-count=1` (a `(cached)` line is not evidence), `make scrub-sessions`, `git diff --cached` read. Final evidence also with `-race`. Real Postgres through `make test-backend`; the DB is never mocked.
- No test needs `ANTHROPIC_API_KEY` or network: LLM calls in tests go through `llm.NewService(llm.NewFakeModel(...), llm.NewPGRecorder(pool), ...)`.
- Hard rule 1: model output is never SQL. The stored rule is `segment.Marshal(parsedNode)`; audience queries are `segment.Compile` output wrapped only by fixed text. Consent filtering stays inside `Compile`.
- Hard rule 4: no truncation anywhere. SMS <= 160, subject <= 80 runes after rendering. Brief <= `llm.MaxBriefRunes` (2000).
- Hard rule 5: `UNIQUE(campaign_id,user_id,channel)` plus a deterministic idempotency key stored on each message row (`sha256(campaignID|userID|channel)` hex), so Phase 6 sends exactly that key.
- Request limits: body <= 64 KiB (`413 body_too_large`), unknown JSON fields and trailing data are errors, body endpoints require `Content-Type: application/json` (`415`), brief 1..2000 runes without control characters other than `\n \r \t`.
- Errors are always `{"error":{"code":"...","message":"..."}}`. LLM errors keep distinct codes. A message is a fixed string per code; `err.Error()` of an LLM or internal error never goes into a response, and neither the brief nor model text goes into a log line (log the code, campaign id and error class).
- The server never logs or returns `config.LLM` values other than through its redacting `String`.

## Decisions to confirm (reject any and I change the tasks)
- **D1 Router:** stdlib `ServeMux`. Go 1.22+ patterns (`POST /campaigns/{id}/approve`) cover everything needed; no dependency to review or pin. Rejected: chi/gorilla (nothing here needs middleware chains or route groups).
- **D2 Endpoints:**
  - `GET /healthz` (process up and DB ping)
  - `POST /campaigns {brief}` -> `201` campaign with segment and audience (draft + one `Service.Segment` call in the same request)
  - `GET /campaigns/{id}` -> `200` campaign
  - `POST /campaigns/{id}/content/stream` -> `text/event-stream` (POST because it creates a revision and costs a model call; the SPA reads it with `fetch`, not `EventSource`)
  - `PUT /campaigns/{id}/content {sms_body,email_subject,email_body}` -> `200` content (human edit, new revision, revalidated)
  - `POST /campaigns/{id}/approve {allow_empty_audience?}` -> `200` campaign
  - SSE events: `preview` (`{sms_body,email_subject,email_body}`, cumulative, display only), `retry` (`{}`, clear the draft), exactly one `final` (`{content,repaired}`, persisted before it is sent; the only event that enables approval) or one `error` (`{code,message}`).
- **D3 A failed segment call keeps the draft.** `llm_calls.campaign_id` has a foreign key, so the draft must exist before the call, and the failed rows (the very ones that explain a bad prompt) stay linked to it. The error response carries `campaign_id`; the draft has no rule, so it cannot get content or approval (`409 segment_missing`). No regenerate endpoint (YAGNI): the marketer posts a new brief. Orphan drafts are a known limit.
- **D4 Audience sizes.** Consent is per channel, so a size is `{sms, email, total}` where `total` is distinct people reachable on at least one channel. `campaigns.segment_size` is the size the campaign currently acts on: the shown total at generation, the approved total after approval.
- **D5 Approval operates on what the human saw, against today's audience.** Content is re-validated with the worst-case first-name length stored in `campaign_contents.validation` at the time it was shown or edited (so the approved text is exactly the text that was validated), then the audience is recomputed (consent changes and new users included) and each recipient is rendered. A recipient whose name is longer than the validated worst case gets `ErrOverLimit`: no message row, counted in `campaigns.skipped_over_limit`, reported. The shown audience is kept in `shown_*` columns and the approved one in `approved_*`; the response reports `audience_changed` when totals differ. Rejected: refusing the whole approval when one new user has a long name (blocks a campaign for one row); silently using the new worst case (approves text nobody validated for those names).
- **D6 Empty audience (ADR-0005 contract).** `warnings: ["empty_audience"]` on create/get. Approving an audience that is empty at approval time answers `409 empty_audience` unless the body says `{"allow_empty_audience": true}`; then the campaign is approved with zero messages. Never silent.
- **D7 State machine.** `draft -> approved` (Phase 5); `approved -> sending -> completed` are defined and tested for Phase 6 to use. `cancelled` exists in the enum but has no transition yet (YAGNI). Approving an already approved/sending/completed campaign returns the stored result (`200`, not an error); a draft that is mid-approval by another request waits on the row lock and then sees `approved`.
- **D8 Catalog per request, no cache.** Three `SELECT DISTINCT` over 5000 users cost milliseconds next to a model call of seconds; a cache adds staleness and invalidation for no gain. Revisit with the data size.
- **D9 Content revisions.** One revision number per campaign: both channel rows (`sms`, `email`) of a revision are written in one transaction with the same number (`source` `llm` or `human_edit`). The latest revision is the current content. `validation` jsonb stores `{"max_first_name_runes": N}`.
- **D10 New migration `0003_campaign_approval.sql`:** `shown_size, shown_sms, shown_email, approved_sms, approved_email int` (null until set), `skipped_over_limit int NOT NULL DEFAULT 0` on `campaigns`.

## File Structure
- `backend/migrations/0003_campaign_approval.sql` (new).
- `backend/internal/campaign/`: `status.go` (state machine), `service.go` (`Service`, `Create`, `Get`, types), `audience.go` (rule -> ids / recipients / worst case), `content.go` (stream, edit, revisions), `approve.go` (`Approve`, `enqueue`, `IdempotencyKey`), and tests next to each.
- `backend/internal/llm/prompt.go` (modify): export `ValidateBrief`.
- `backend/internal/api/`: `api.go` (router, `Server`), `errors.go` (code table, mapping), `json.go` (decode limits, write helpers), `handlers.go`, `sse.go`, tests.
- `backend/internal/config/server.go` (new): `LoadServer`. `backend/cmd/server/main.go` (new). `docker-compose.yml`, `backend/Dockerfile` comment, `.env.example` (modify).
- `docs/adr/0006-campaign-api.md`, `DECISIONS.md`, `README.md`, `ai-sessions/README.md` (end of phase).

## Review Focus
Inputs the spec implies but no happy-path test exercises. Each has a test in the task named in brackets.
1. **Consent revoked, or a user added, between the audience preview and approval:** the revoked person gets no message, the stored `shown_*` and `approved_*` differ, the response says `audience_changed`. [Task 5]
2. **A user with a first name longer than the validated worst case appears before approval:** that recipient is skipped and counted, nobody's text is cut, the rest are queued. [Task 5]
3. **Empty audience** (valid rule, nobody matches; or everyone revoked before approval): warning at create/get, `409 empty_audience` at approval without the flag. [Task 3, 5]
4. **Hostile request shapes:** brief with `\u0000` (Postgres text cannot hold it; must be a 400, not a 500), 2001-rune brief, 65 KiB body, unknown field, trailing JSON after the object, wrong content type, malformed or foreign UUID in the path. [Task 6]
5. **Client leaves mid-stream:** no repair call starts, no content revision is written, the `llm_calls` row of the call that ran is still there; and a model answer containing a canary string never appears in any response body or log line. [Task 4, 7]

---

### Task 1: Migration 0003 and the status state machine

**Files:**
- Create: `backend/migrations/0003_campaign_approval.sql`, `backend/internal/campaign/status.go`
- Test: `backend/internal/store/migrate_test.go` (extend), `backend/internal/campaign/status_test.go`

**Interfaces:**
- Produces: `type Status string` with `StatusDraft, StatusApproved, StatusSending, StatusCompleted, StatusCancelled` (values equal the `campaign_status` enum labels); `func CanTransition(from, to Status) bool`; `var ErrInvalidTransition`; `func Transition(from, to Status) error` (nil or an error wrapping `ErrInvalidTransition`).

- [ ] **Step 1: Write the failing tests.** `TestMigration0003_Columns`: on `testdb.New(t)`, `information_schema.columns` lists the six new `campaigns` columns, and `skipped_over_limit` is `NOT NULL` default 0. `TestTransitions_AllPairs`: iterate all 5x5 status pairs; exactly `{draft->approved, approved->sending, sending->completed}` are allowed; every other pair (including self-transitions and anything out of `completed`/`cancelled`) returns an error `errors.Is(err, ErrInvalidTransition)`.
- [ ] **Step 2: Run** `cd backend && TEST_DATABASE_URL=... go test -count=1 ./internal/campaign ./internal/store 2>&1 | tail -30` (or `make test-backend`). Expected: FAIL (missing column / undefined `Transition`).
- [ ] **Step 3: Implement** the migration (D10 columns, plain `ALTER TABLE campaigns ADD COLUMN ...`) and `status.go` (one allowed-pairs map; the only definition).
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): add campaign audience audit columns` (migration + test) and `feat(campaign): add campaign status state machine`.

### Task 2: Audience queries

**Files:**
- Create: `backend/internal/campaign/audience.go`
- Test: `backend/internal/campaign/audience_test.go`

**Interfaces:**
- Consumes: `segment.Node`, `segment.Compile(n, segment.Channel, clock.Clock) (Compiled, error)`, `store.LoadCatalog`.
- Produces: `type Counts struct{ SMS, Email, Total int }`; `type recipient struct{ ID int64; FirstName string }`; `type querier interface` (the `Query/QueryRow/Exec` subset shared by `*pgxpool.Pool` and `pgx.Tx`); `func audienceIDs(ctx, q querier, n segment.Node, clk clock.Clock) (sms, email []int64, err error)`; `func counts(sms, email []int64) Counts` (Total = size of the union); `func worstFirstName(ctx, q, ids []int64) (int, error)` (`SELECT coalesce(max(char_length(first_name)),0) FROM users WHERE id = ANY($1)`); `func recipients(ctx, q, n, ch segment.Channel, clk) ([]recipient, error)` (the compiled SQL wrapped as `SELECT x.id, x.first_name FROM users x WHERE x.id IN (<compiled.SQL>) ORDER BY x.id`, args passed through unchanged).

- [ ] **Step 1: Write failing tests** against `testdb.New` + a small hand-built dataset (not the 5000-user seed): `TestAudience_PerChannelConsent` (a user with sms granted/email revoked appears in `sms` only; revoked/missing consent rows appear nowhere; `counts` union counts that person once); `TestWorstFirstName` (max over the given ids only, a name with `ş`/`İ` counts runes not bytes, empty ids -> 0); `TestRecipients_MatchIDs` (same users as `audienceIDs`, names attached).
- [ ] **Step 2: Run** `-run 'Audience|Worst|Recipients'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** as specified; `recipients` must not touch rule values (they stay `Compiled.Args`).
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(campaign): add per-channel audience queries`.

### Task 3: Service, `Create` and `Get`

**Files:**
- Create: `backend/internal/campaign/service.go`
- Modify: `backend/internal/llm/prompt.go` (add `func ValidateBrief(brief string) error` = the existing `checkBrief`, which `Service` also calls)
- Test: `backend/internal/campaign/service_test.go`

**Interfaces:**
- Consumes: Task 1, 2; `llm.Client`; `store.LoadCatalog`; `segment.Catalog(store.Catalog)`.
- Produces:
  - `type Deps struct{ Pool *pgxpool.Pool; LLM llm.Client; Clock clock.Clock; Model string }`; `func NewService(Deps) *Service`
  - `var ErrNotFound, ErrInvalidState, ErrNoSegment, ErrNoContent, ErrEmptyAudience`; `var ErrBriefInvalid` (control characters)
  - `type Campaign struct{ ID, Brief string; Status Status; Model string; CreatedAt time.Time; Segment *SegmentInfo; Content *ContentView; Approval *ApprovalInfo }`
  - `type SegmentInfo struct{ Rule json.RawMessage; Shown Counts; Warnings []string }` (warnings from `segment.AudienceWarnings(Shown.Total)`)
  - `type ContentView struct{ Revision int; Source string; SMSBody, EmailSubject, EmailBody string; MaxFirstNameRunes int }`
  - `type ApprovalInfo struct{ ApprovedAt time.Time; Approved, Queued Counts; SkippedOverLimit int; Warnings []string }` (`Queued` counted from `messages` per channel; warnings `audience_changed` when `Approved.Total != Shown.Total`)
  - `func (s *Service) Create(ctx, brief string) (Campaign, error)`: `ValidateBrief` + control-character check before any insert; insert draft (`llm_model = Deps.Model`); `LoadCatalog`; `LLM.Segment`; compute counts with `audienceIDs`; one `UPDATE` storing `segment_rule` (the `RuleJSON`), `segment_size`, `shown_*`. On any error after the insert the returned `Campaign` has `ID` set.
  - `func (s *Service) Get(ctx, id string) (Campaign, error)`: malformed uuid -> `ErrNotFound`; returns latest content revision and approval info when present.

- [ ] **Step 1: Write failing tests** (FakeModel scripted with the sample brief's rule `{"and":[{"field":"city","op":"eq","value":"Istanbul"},...]}` over a small hand-built dataset): `TestCreate_StoresRuleAndAudience` (row has `segment_rule` equal to `segment.Marshal` of the parsed rule, `shown_*` and `segment_size` match an independent count, `llm_calls` row carries `campaign_id`); `TestCreate_EmptyAudienceWarns` (valid catalog value, nobody matches: `Warnings == ["empty_audience"]`, status still draft); `TestCreate_BriefRejectedBeforeInsert` (blank, 2001 runes, `"a\x00b"`: errors `llm.ErrBriefEmpty` / `llm.ErrBriefTooLong` / `ErrBriefInvalid`, zero `campaigns` rows, zero model calls); `TestCreate_LLMFailureKeepsDraft` (script `invalid` twice: `errors.Is(err, llm.ErrInvalidOutput)`, one draft row without rule, `Campaign.ID` set, two `llm_calls` rows linked to it, second `repaired`); `TestGet_NotFound` (random uuid and `"not-a-uuid"` both `ErrNotFound`).
- [ ] **Step 2: Run** `-run 'Create|Get'`. Expected: FAIL.
- [ ] **Step 3: Implement** as specified. IDs are validated with a strict 36-character hex-and-dash check before reaching SQL.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(llm): export ValidateBrief` then `feat(campaign): create a draft with a validated segment and audience size`.

### Task 4: Content stream, human edit, revisions

**Files:**
- Create: `backend/internal/campaign/content.go`
- Test: `backend/internal/campaign/content_test.go`

**Interfaces:**
- Consumes: Task 3; `llm.Client.StreamContent`, `llm.ContentRequest`, `llm.PartialContent`, `llm.EventKind`; `content.Validate`, `content.WorstCase`.
- Produces:
  - `type ContentEvent struct{ Kind llm.EventKind; Partial llm.PartialContent; Content *ContentView; Repaired bool; Err error }`
  - `func (s *Service) StreamContent(ctx, id string) (iter.Seq[ContentEvent], error)`: the eager part returns `ErrNotFound` / `ErrInvalidState` (not draft) / `ErrNoSegment`; the sequence yields `preview`, optional `retry`, then one `final` (both channel rows of the new `llm` revision written in one transaction under `SELECT ... FOR UPDATE` of the campaign row, with `validation = {"max_first_name_runes": N}` from `worstFirstName` over the current audience, before the event is yielded) or one `error`. `ContentRequest.Audience` uses the stored size and rule; no user data goes to the model.
  - `func (s *Service) EditContent(ctx, id string, c content.Content) (ContentView, error)`: draft only; `content.Validate(c, fresh WorstCase)`; a validation error returns the `content` error unchanged (it quotes the editor's own text, at most 40 runes) and writes nothing; success writes a `human_edit` revision.

- [ ] **Step 1: Write failing tests:** `TestStream_FinalPersistsBothChannels` (events are previews then one final; `campaign_contents` has `sms` and `email` rows with revision 1, `source='llm'`, `validation` holds N equal to the independent `max(char_length)` over the audience; the sms row has NULL subject); `TestStream_SecondRevision` (revision 2, rows of revision 1 untouched); `TestStream_ErrorWritesNothing` (script invalid x2: one `error` event satisfying `errors.Is(ErrInvalidOutput)`, no content rows, two `llm_calls` rows); `TestStream_ClientLeaves` (break out of the range loop after the first preview: at most one model call recorded, no content rows, no repair call); `TestStream_NotDraft` (approved campaign -> `ErrInvalidState`; campaign without rule -> `ErrNoSegment`); `TestEdit_NewRevisionRevalidated` (`human_edit` revision N+1; an over-limit SMS (161 runes), an unknown `{{var}}` and a subject with `\r\n` each fail with `errors.Is(err, content.ErrInvalidContent)` and add no row); `TestEdit_UsesFreshWorstCase` (a 70-rune first name in the audience makes a 100-rune SMS containing `{{first_name}}` invalid even though it passed for a short-name audience).
- [ ] **Step 2: Run** `-run 'Stream|Edit'`. Expected: FAIL.
- [ ] **Step 3: Implement.** The final event is built only from the `*content.Validated` the model layer produced; its `Content()` is what is stored.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(campaign): stream content and store revisions` and `feat(campaign): revalidate human content edits`.

### Task 5: Approval (the transaction)

**Files:**
- Create: `backend/internal/campaign/approve.go`
- Test: `backend/internal/campaign/approve_test.go`

**Interfaces:**
- Consumes: Tasks 1-4; `content.Validated.Render`, `content.ErrOverLimit`, `provider`-independent channel strings `"sms"|"email"`.
- Produces:
  - `type ApproveOptions struct{ AllowEmptyAudience bool }`
  - `func IdempotencyKey(campaignID string, userID int64, ch segment.Channel) string` (hex `sha256` of `campaignID|userID|channel`)
  - `func (s *Service) Approve(ctx, id string, o ApproveOptions) (Campaign, error)`
  - `func enqueue(ctx, tx pgx.Tx, campaignID string, ch segment.Channel, v content.Validated, rs []recipient) (queued, skipped int, err error)`: renders per recipient (`{"first_name": r.FirstName}`), one batched `INSERT INTO messages (...) SELECT ... FROM unnest(...) ON CONFLICT DO NOTHING`; `queued` is the rows actually inserted; a recipient whose render returns `ErrOverLimit` is counted in `skipped` and not inserted; any other render error aborts.
- Algorithm (one transaction): `SELECT ... FOR UPDATE` the campaign row -> if status is approved/sending/completed return the stored view (idempotent); cancelled -> `ErrInvalidState`; no rule -> `ErrNoSegment`; no content revision -> `ErrNoContent` -> `content.Validate(stored content, WorstCase{stored N})` into a `Validated` (an error here is `ErrInvalidContent`, nothing queued) -> `segment.Parse` + `Validate` of the stored rule -> `recipients` per channel -> total 0 and not `AllowEmptyAudience` -> `ErrEmptyAudience` -> `Transition(draft, approved)` -> `enqueue` per channel -> `UPDATE campaigns SET status='approved', approved_at=clock.Now(), segment_rule=<Marshal of the parsed rule>, segment_size=<approved total>, approved_sms, approved_email, skipped_over_limit ... WHERE id=$1 AND status='draft'` (0 rows affected is an error) -> commit.

- [ ] **Step 1: Write failing tests (real Postgres, small hand-built dataset, `-race`):**
  - `TestApprove_QueuesRenderedMessages`: after approval `messages` has exactly one row per (user, channel) in the audience; `rendered_body` has the user's real first name, no `{{`; `rendered_subject` NULL for sms; `idempotency_key == IdempotencyKey(...)`; `status='queued'`, `next_attempt_at <= now`; campaign `approved`, `approved_at` set.
  - `TestApprove_Twice_IsIdempotent`: second call returns the same view, message count unchanged, no error.
  - `TestApprove_ConcurrentDouble`: 8 goroutines released by one barrier all return success with identical `ApprovedAt` and `Queued`; `SELECT count(*) FROM messages WHERE campaign_id=$1` equals the audience size per channel; no goroutine returns an error.
  - `TestEnqueue_ConflictDoNothing`: call `enqueue` twice in two transactions for the same campaign and recipients: second `queued == 0`, row count unchanged (this, not the approval test, pins `ON CONFLICT` because the row lock hides it there).
  - `TestApprove_ConsentRevokedAfterPreview` (Review Focus 1): preview, then revoke one sms consent and add one new consenting user: no message for the revoked user, one for the new user, `shown_sms != approved_sms`, `segment_size == approved total`, `shown_size` unchanged, `Approval.Warnings` contains `audience_changed`, `segment_rule` byte-equal to before.
  - `TestApprove_LongNameAfterValidation` (Review Focus 2): content validated while the longest name is short; insert a 70-rune first-name user in the audience with a template that fits only for short names: that user has no message row, `skipped_over_limit == 1`, others queued, no stored `rendered_body` is cut (all contain full names).
  - `TestEnqueue_SkipsOverLimitRecipient`: `Validated` built with `WorstCase{0}` and a long-name recipient: `skipped == 1`, other recipients inserted.
  - `TestApprove_EmptyAudience` (Review Focus 3): everyone revoked before approval -> `ErrEmptyAudience`, status still `draft`, zero messages; with `AllowEmptyAudience` -> approved, zero messages.
  - `TestApprove_Preconditions`: no rule -> `ErrNoSegment`; no content -> `ErrNoContent`; cancelled -> `ErrInvalidState`; unknown id -> `ErrNotFound`; after approval `StreamContent` and `EditContent` return `ErrInvalidState` and add no revision.
  - `TestApprove_RollsBackOnFailure`: force `enqueue` to fail on the second channel (e.g. pre-insert a conflicting `idempotency_key` for one sms recipient under another campaign): campaign stays `draft`, zero messages from this campaign.
- [ ] **Step 2: Run** `go test -count=1 -race -run 'Approve|Enqueue' ./internal/campaign`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** per the algorithm. Comment the lock: it is what makes a second approval see `approved`; `ON CONFLICT DO NOTHING` is the second line of defence.
- [ ] **Step 4: Run.** Expected: PASS, also with `-race -count=3`.
- [ ] **Step 5: Commit** `feat(campaign): approve a campaign into queued messages`.

### Task 6: HTTP layer, JSON endpoints and errors

**Files:**
- Create: `backend/internal/api/api.go`, `errors.go`, `json.go`, `handlers.go`
- Test: `backend/internal/api/api_test.go`, `errors_test.go`

**Interfaces:**
- Consumes: `*campaign.Service`; `llm` error sentinels; `content` sentinels.
- Produces:
  - `func New(svc *campaign.Service, ping func(context.Context) error, log *slog.Logger) http.Handler` (a `ServeMux`; routes in D2)
  - Error code table (fixed message per code, one place): `invalid_request 400`, `brief_empty 400`, `brief_too_long 400`, `brief_invalid 400`, `not_found 404`, `body_too_large 413`, `unsupported_media_type 415`, `invalid_state 409`, `segment_missing 409`, `content_missing 409`, `empty_audience 409`, `content_invalid 422`, `content_over_limit 422`, `llm_refused 422`, `llm_invalid_output 502`, `llm_truncated 502`, `llm_unavailable 502`, `llm_misconfigured 503`, `internal 500`. `func problem(err error) (status int, code string)` maps with `errors.Is` (`content_over_limit` before `content_invalid`, since over-limit errors wrap both). Context cancellation maps to no write.
  - `func decodeJSON(w, r, dst any) error`: `MaxBytesReader` 64 KiB, `DisallowUnknownFields`, exactly one JSON value, `Content-Type` check.
  - Response DTOs with snake_case tags (campaign, segment, content, approval); `campaign_id` included in create errors where the draft exists.

- [ ] **Step 1: Write failing tests with `httptest` over a real-Postgres `campaign.Service` and a FakeModel:** `TestCreateCampaign_201` (body shape: id, status `draft`, `segment.rule`, `segment.audience {sms,email,total}`, `warnings: []`); `TestHostileRequests` (Review Focus 4, table: brief `"a\u0000b"` -> 400 `brief_invalid`; 2001 runes -> 400 `brief_too_long`; blank -> 400 `brief_empty`; 65 KiB body -> 413; `{"brief":"x","extra":1}` -> 400 `invalid_request`; `{"brief":"x"} {"brief":"y"}` -> 400; `text/plain` -> 415; `GET /campaigns/not-a-uuid` and unknown uuid -> identical 404 bodies; none of them creates a campaign row or a model call); `TestLLMErrorsDistinct` (table: FakeModel scripts for invalid x2, `max_tokens`, refusal, provider error, `ErrConfig` give `llm_invalid_output`, `llm_truncated`, `llm_refused`, `llm_unavailable`, `llm_misconfigured` with the statuses above; each body carries `campaign_id`); `TestNoLeak` (FakeModel answers `{"canary":"CANARY-7f3a"}` and a closed pool/forced DB error: no response body and no captured log line contains `CANARY-7f3a`, `pgx`, `SQL`, `goroutine`, or the brief text; the DB error is `500 internal` with the fixed message); `TestEditContent_*` (`200` revision 2 `human_edit`; over-limit -> `422 content_over_limit`; unknown var -> `422 content_invalid`); `TestApprove_*` (`200` with `approval.queued`; second call `200` same body; empty audience -> `409 empty_audience`, with `{"allow_empty_audience":true}` -> `200`; unknown field in the approve body -> 400); `TestHealthz` (`200`; `503` when `ping` fails, body free of the ping error).
- [ ] **Step 2: Run** `go test -count=1 ./internal/api 2>&1 | tail -30`. Expected: FAIL (package missing).
- [ ] **Step 3: Implement.** Handlers set a per-request write deadline with `http.NewResponseController(w).SetWriteDeadline` (3 minutes; two model calls can take two minutes) because `cmd/server` leaves `WriteTimeout` at 0 for SSE. Log: method, route pattern, status, code, campaign id, error class only.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(api): add campaign handlers with uniform errors and request limits`.

### Task 7: SSE content stream endpoint

**Files:**
- Create: `backend/internal/api/sse.go`
- Test: `backend/internal/api/sse_test.go`

**Interfaces:**
- Consumes: Task 4 `StreamContent`; Task 6 `problem`.
- Produces: handler for `POST /campaigns/{id}/content/stream`. Pre-stream errors (`not_found`, `invalid_state`, `segment_missing`) are ordinary JSON errors with their statuses and no SSE headers. After that: `200`, `Content-Type: text/event-stream`, `Cache-Control: no-cache`, `X-Accel-Buffering: no`, one `flush` per event, per-event write deadline of 10 s; events as in D2. Event `error` data is `{code,message}` from the same table.

- [ ] **Step 1: Write failing tests** with a real `httptest.Server` and an SSE line parser in the test: `TestSSE_PreviewsThenOneFinal` (FakeModel with deltas: >= 1 `preview`, exactly one `final` last, `final.content.revision == 1`, the DB has the revision before the client reads `final`); `TestSSE_RetryThenFinal` (first answer over limit, second fine: `retry` precedes `final`, `repaired: true`); `TestSSE_ErrorEvent` (invalid x2: last event `error` with `llm_invalid_output`, no `final`, body contains no model text, canary check as Task 6); `TestSSE_PreStreamErrorsAreJSON` (unknown id 404, approved campaign 409, content-type is `application/json`); `TestSSE_ClientDisconnect` (Review Focus 5: cancel the request after the first preview; poll until the handler returns; `llm_calls` count <= 1, no `campaign_contents` rows, no goroutine left: `goleak`-style check by comparing `runtime.NumGoroutine` after a settle loop, or the handler's done channel).
- [ ] **Step 2: Run** `go test -count=1 -race -run SSE ./internal/api`. Expected: FAIL.
- [ ] **Step 3: Implement** using `http.Flusher` (fail with 500 `internal` before any header when the writer cannot flush).
- [ ] **Step 4: Run.** Expected: PASS with `-race -count=3`.
- [ ] **Step 5: Commit** `feat(api): stream campaign content over SSE`.

### Task 8: `cmd/server`, config, compose

**Files:**
- Create: `backend/internal/config/server.go`, `backend/cmd/server/main.go`
- Modify: `docker-compose.yml` (service `server`), `backend/Dockerfile` (comment only), `.env.example`
- Test: `backend/internal/config/server_test.go`

**Interfaces:**
- Produces: `config.Server{ Addr string; DatabaseURL string }`, `func LoadServer() (Server, error)` (`SERVER_ADDR` default `:8080`, `DATABASE_URL` required, error names the variable, mirrors `mockprovider` config style); `cmd/server` flag `-role` (only `api` is accepted; any other value exits with a message that the worker role arrives in Phase 6), builds pool, `llm.New(cfgLLM, llm.NewPGRecorder(pool))`, `campaign.NewService`, `api.New`, `http.Server{ReadHeaderTimeout: 5s, ReadTimeout: 15s, IdleTimeout: 60s, WriteTimeout: 0}`, graceful shutdown on SIGINT/SIGTERM (same shape as `cmd/mockprovider`), logs the redacted LLM config only.
- Compose `server`: builds `./backend`, `command: ["server"]`, `depends_on` postgres healthy and `seed` `service_completed_successfully`, `127.0.0.1:8080:8080`, env `DATABASE_URL`, `LLM_*`, `ANTHROPIC_API_KEY`, healthcheck `wget -qO- http://127.0.0.1:8080/healthz`.

- [ ] **Step 1: Write failing tests:** `TestLoadServer_Defaults`, `TestLoadServer_MissingDatabaseURL` (error text names `DATABASE_URL`), `TestLoadServer_AddrOverride`.
- [ ] **Step 2: Run** `go test -count=1 ./internal/config`. Expected: FAIL.
- [ ] **Step 3: Implement** the config, `main.go` and the compose service.
- [ ] **Step 4: Verify:** config tests pass; `go build ./...`; `docker compose up -d --build` then `curl -s localhost:8080/healthz`, then with `LLM_MODE=mock`: `POST /campaigns` with the sample brief, `POST .../content/stream`, `POST .../approve` twice, and `docker compose exec postgres psql -c "select channel,count(*) from messages group by 1"` equals the printed audience; `docker compose down -v`. Paste the output.
- [ ] **Step 5: Commit** `feat(api): add the server command and compose service`.

### Task 9: Live check with Haiku (needs a key; otherwise reported as owed)

**Files:** possibly `backend/internal/llm/prompt.go` and its tests; nothing else unless a defect shows up.

- [ ] **Step 1:** If `ANTHROPIC_API_KEY` is not available to the session, say so and stop this task (it stays owed, like the Phase 4 live run). If it is: `LLM_MODE=anthropic LLM_MODEL=claude-haiku-5-5 LLM_MAX_TOKENS=2048` against the compose stack, post the sample brief (Turkish, `İstanbul`) five times.
- [ ] **Step 2:** For every row of `llm_calls` with `repaired = true` or non-empty `validation_errors` read the `validation_errors` and `raw_response->>'tool_input'`: the cause of the first failure from Phase 4 is still unknown. Record the finding in ADR-0006.
- [ ] **Step 3:** If the cause is an ambiguity in the prompt or schema (for example the `İstanbul` -> `Istanbul` mapping, `within_days` wording, the `where` shape), write a failing test that pins the new prompt text or the schema property, fix it, rerun the five briefs and compare the `repaired` rate. If the cause is the model's alone, record it and change nothing.
- [ ] **Step 4: Commit** `fix(llm): ...` only if a defect was fixed.

### Task 10: Review, mutation evidence, docs

- [ ] **Step 1: Mutations**, each run with the relevant tests and each expected to turn a named test red, then reverted: remove `ON CONFLICT DO NOTHING` (`TestEnqueue_ConflictDoNothing`); remove `FOR UPDATE` on the campaign row (`TestApprove_ConcurrentDouble`, run with `-count=20`; report honestly if it does not fail); skip the consent filter by replacing `Compile` in `recipients` with a query over all users (`TestApprove_ConsentRevokedAfterPreview`, `TestAudience_PerChannelConsent`); build `Validated` with `content.Validated{}` or skip `content.Validate` in `Approve` (must not compile or `Render` returns `ErrNotValidated`: `TestApprove_QueuesRenderedMessages`); treat `ErrOverLimit` as a cut instead of a skip (`TestApprove_LongNameAfterValidation`); drop the `status='draft'` guard (`TestApprove_Preconditions`); drop `DisallowUnknownFields` and `MaxBytesReader` (`TestHostileRequests`); return `err.Error()` in the response (`TestNoLeak`); drop the `Transition` check (`TestTransitions_AllPairs` / `TestApprove_*`).
- [ ] **Step 2: Fresh review** by a separate reviewer on the most capable model (`superpowers:requesting-code-review`), prompted for: the double-approval race, state transitions, idempotency (including a retry after a client timeout), error and log leakage, request limits, SSE disconnects. Each finding gets a RED test before its fix.
- [ ] **Step 3: Docs:** `docs/adr/0006-campaign-api.md` (context, decisions D1-D10, rejected alternatives, known limits: no auth and no rate limit on the model-calling endpoints so cost is unbounded, orphan failed drafts, audience ids held in memory (fine to tens of thousands of users), human edits may contain bidi/zero-width characters because `Validate` rejects only control characters (new entry path, ADR-0005 limit still applies), no phone check at enqueue (the seed guarantees a phone for every sms-consented user), Haiku finding from Task 9; **notes for Phase 6:** the dispatcher treats provider 422 as a permanent error, `ErrMalformedResponse` is recorded as ambiguous, rows carry the final `idempotency_key` and rendered text, the `approved -> sending -> completed` transitions are defined in `campaign.Transition`); one `DECISIONS.md` row; README architecture and "Not built yet" updated; `ai-sessions/README.md` row prepared (what the AI proposed, how it was verified, changed or rejected; the owner exports the session).
- [ ] **Step 4: Final evidence:** `make test` and `cd backend && go vet ./... && go test -count=1 -race ./... 2>&1 | tail -30` (not cached), `make scrub-sessions`, `git status` clean. Commits: `docs: add ADR-0006 ...` and `docs: update README ...`.

## Self-review notes
- Spec coverage: steps 1-5 of "Request flow" map to Tasks 3, 4, 5; `campaign_contents` revisions with `source=human_edit` to Task 4; `UNIQUE` + `ON CONFLICT DO NOTHING` to Task 5; ADR-0005 contract (warning, worst case per audience, render at enqueue, `ErrOverLimit` counted) to Tasks 3-5; request limits and error format to Task 6; SSE shape to Task 7; Haiku carry-over to Task 9; Phase 6 notes and the bidi reminder to Task 10.
- Type names are used identically across tasks (`Counts`, `recipient`, `ContentView`, `ApproveOptions`, `Campaign`).
- Not built here: dispatch, worker, rate limit, retry, `/metrics`, dashboard SSE, frontend, CORS (the SPA is served behind a proxy in Phase 7), auth.
