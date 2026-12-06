# ADR-0006: Campaign API, approval and the queue hand-off

Status: accepted (2026-12-02)

## Context
Phase 5 connects the marketer to Phases 3-4: brief -> audience and size -> streamed copy -> edit -> approval. Approval is the moment the system commits to sending, so it must be idempotent, auditable and honest about what changed since the marketer looked (CLAUDE.md hard rules 1, 4, 5). Sending itself (worker, rate limit, retry, metrics, dashboard) is Phase 6; approval only writes `messages` rows.

## Decision
- **D1 Router: stdlib `net/http` `ServeMux`** (method and `{id}` patterns). Nothing here needs middleware chains or route groups; no dependency to review.
- **D2 Endpoints.** `GET /healthz` (process and DB ping); `POST /campaigns {brief}` -> 201 campaign with rule and audience; `GET /campaigns/{id}`; `POST /campaigns/{id}/content/stream` (SSE; POST because it costs a model call and creates a revision, so the SPA reads it with `fetch`); `PUT /campaigns/{id}/content {sms_body,email_subject,email_body}`; `POST /campaigns/{id}/approve {revision, allow_empty_audience?}`. SSE events: `preview` (cumulative, display only), `retry` (clear the draft), then exactly one `final` (stored before it is sent) or one `error`.
- **D3 A failed segment call keeps the draft.** `llm_calls.campaign_id` is a foreign key, so the draft exists before the call and the failed audit rows stay linked to it. The error body carries `campaign_id`. A draft without a rule cannot get content or approval (`409 segment_missing`). No regenerate endpoint: post a new brief.
- **D4 Audience size is `{sms, email, total}`.** Consent is per channel; `total` is distinct people reachable on at least one. `campaigns.segment_size` is the size the campaign currently acts on (shown at generation, approved total after approval).
- **D5 Approval operates on what the human saw, against today's audience.** In one transaction: lock the campaign row (`SELECT ... FOR UPDATE`), re-validate the stored content with the worst-case first-name length stored in `campaign_contents.validation` when it was shown or edited (so the approved text is exactly the validated text, and `content.Validated` is required by type to render), recompute the audience from the stored rule (`Compile`, consent filter included), render per recipient, insert with `ON CONFLICT DO NOTHING`, mark approved. A recipient whose name no longer fits gets `content.ErrOverLimit`: no row, counted in `campaigns.skipped_over_limit`, reported. What was shown stays in `shown_*`; what was approved is in `approved_*` and `segment_size`; the response says `audience_changed` when the sizes differ. Rejected: refusing the whole approval for one long new name (one row would block a campaign); silently validating with the new worst case (approves text nobody validated for those names).
- **D5b Approval names the revision.** The body must carry the content `revision` the marketer reviewed; if a newer one exists (a regenerate, a second tab) the answer is `409 content_changed` and nothing is queued, so text nobody read is never sent. Without a revision the answer is `400 revision_required`. A retry of an approval that already happened needs no revision and returns the stored result. Found by the final review; `TestApprove_PinsTheRevisionTheHumanSaw`.
- **D6 Empty audience (ADR-0005 contract).** `warnings: ["empty_audience"]` on create and get. Approving when the audience is empty now is `409 empty_audience` unless the body says `{"allow_empty_audience": true}`; then the campaign is approved with zero messages. Never silent.
- **D7 State machine.** `draft -> approved` here; `approved -> sending -> completed` are defined and tested for Phase 6; `cancelled` has no transition yet. Approving an approved/sending/completed campaign returns the stored result (200). A concurrent second approval waits on the row lock and then sees `approved`; `ON CONFLICT DO NOTHING` is the second line of defence and has its own test (the lock hides it in the approval tests).
- **D8 Catalog per request, no cache.** Three `SELECT DISTINCT` over the users table cost milliseconds next to a model call of seconds; a cache adds staleness and invalidation for no gain. Revisit with the data size.
- **D9 Content revisions.** One revision number per campaign; both channel rows of a revision are written in one transaction with the same number (`source` `llm` or `human_edit`). The latest revision is the current content. `validation` jsonb holds `{"max_first_name_runes": N}`.
- **D10 Migration 0003** adds `shown_size/shown_sms/shown_email`, `approved_sms/approved_email` and `skipped_over_limit` to `campaigns`.
- **Idempotency key** `sha256(campaignID|userID|channel)` hex is stored on each message row; Phase 6 sends exactly that key to the provider.
- **Errors.** One format, `{"error":{"code","message"}}`, one fixed message per code (`internal/api/errors.go`). LLM errors keep their own codes (`llm_invalid_output`, `llm_truncated`, `llm_refused`, `llm_unavailable`, `llm_misconfigured`). Error values are never returned; model-related error text is never logged (class and code only); an internal error's text is quoted and cut to 300 bytes in the log. The brief is never logged.
- **Request limits.** Body 64 KiB, one JSON object, unknown fields rejected, `Content-Type: application/json` required whenever there is a body (so a cross-origin page needs a CORS preflight for create, edit and approve; the bodyless `content/stream` POST is a simple request and is not covered), brief 1..2000 runes without control characters other than newline, CR and tab (Postgres text cannot hold NUL). The server has no `WriteTimeout` because SSE is long; each SSE event write has 10 seconds, and `POST /campaigns` alone sets a fixed 3-minute write deadline (it can make two model calls; a `LLM_TIMEOUT_SECONDS` above about 85 would outlast it).

## Alternatives rejected
- chi/gorilla router; a regenerate endpoint; a per-process catalog cache; storing approved content as a separate table; counting `skipped` per recipient instead of per recipient-channel pair (see limits).
- Approving without re-validating (storing `Validated` is impossible, it is a type), or re-validating with the new worst case.

## Consequences
- Every approval is auditable: rule, shown vs approved sizes, skipped count, rendered text and idempotency key per message.
- Nothing is sent yet: `messages` rows are `queued` with `next_attempt_at = now()`.

## Known limits
- **No authentication, no rate limit.** A design non-goal. Campaign ids are unguessable UUIDs and the compose port is bound to localhost, but anyone who can reach the port can create campaigns and spend model calls (cost is unbounded). Host/Origin validation against DNS rebinding is not implemented either. Before exposing the API or running `LLM_MODE=anthropic` on a shared host, add authentication, a Host/Origin check and a limit on model-calling requests.
- Orphan drafts after failed segment calls (D3).
- `audience_changed` compares sizes, not membership: one person out and one in is not flagged. The message rows and consents are the record.
- `content.Render` is all-or-nothing, so a recipient whose copy is over a limit in any field is skipped on every channel they are in; `skipped_over_limit` counts recipient-channel pairs. A long name that only breaks the email subject also skips the SMS.
- The audience is held in memory as ids (and names at approval); fine for tens of thousands of users, not millions.
- Human edits may contain bidi and zero-width characters: `Validate` rejects control characters only (the ADR-0005 limit, now reachable from a new entry path).
- No phone check at enqueue: an SMS recipient with a NULL phone is queued. The seed gives every SMS-consented user a phone.
- Smaller review findings left as they are: the idempotency key hashes the id as written in the URL (an upper-case UUID gives other keys than the lower-case one; a second approval is idempotent anyway); `encoding/json` matches keys case-insensitively and keeps the last duplicate; a chunked empty approve body is a 400; mux-level 404/405 are plain text; `Shutdown` past 10 s with an open stream exits 1 without closing it; if every recipient is skipped the approval still succeeds and only `skipped_over_limit` says so.
- Haiku (`claude-haiku-5-5`, `LLM_MAX_TOKENS=2048`): the first segment attempt failed validation in about a quarter of live runs, always recovered by the one repair call. Causes seen: the rule wrapped in a key (`"node"`, after the rename `"rule"`), and an array sent as a JSON string. A tool-description variant removed the wrapper but showed the string form; it was not kept. The default model (`claude-sonnet-5-5`) passed first time in every run.

## Notes for Phase 6
- The dispatcher treats a provider 422 as a permanent error; `ErrMalformedResponse` is recorded as ambiguous (ADR-0003).
- Rows already carry the final `idempotency_key` and rendered text; the dispatcher joins `users` for the address and re-checks consent at send time.
- Write `approved -> sending -> completed` through `campaign.Transition`. A campaign approved with an empty audience has zero messages: the dispatcher must complete it, or it stays `approved` forever.
- `messages` rows of one approval all become due at once (`next_attempt_at = now()`): the rate limiter, not insertion, paces them.

## Updated (2026-12-03)
- "Nothing is sent yet" and the notes for Phase 6 describe the state at that time. The dispatcher exists ([ADR-0007](0007-queue-and-dispatch.md)) and completes campaigns with no messages.

## Updated (2026-12-06)
- **One exception to "one fixed message per code":** `422 brief_unsupported` also carries `reason`, the model's own sentence about which part of the brief cannot be expressed. It is bounded to one line of 200 code points without control or invisible characters, shown as plain text and never logged ([ADR-0009](0009-real-model-eval-and-strict.md)).
- **D7 gains one edge:** `completed -> sending`, the manual retry of failed messages ([ADR-0011](0011-campaign-list-and-manual-retry.md)). The same ADR adds a campaign list, which ends the protection unguessable ids gave (see "Known limits" there).

## Updated (2026-12-06, Phase 13)
- **D7 gains `approved -> cancelled`** and approval takes an optional `send_at` (RFC 3339, window 60 s past to 30 days ahead, validated only by the approval that leaves `draft`); `POST /campaigns/{id}/cancel` is new. New codes with fixed sentences: `send_at_invalid` 400, `send_at_in_past` 422, `send_at_too_far` 422, `cancel_too_late` 409. Every time the API returns is UTC. See [ADR-0012](0012-scheduled-sending.md).
