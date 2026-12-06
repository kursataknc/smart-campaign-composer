# ADR-0011: Campaign list, failed messages and manual retry

Status: accepted (2026-12-06)

## Context
A marketer could reopen only the last campaign this browser remembered, saw failures only as a number, and could do nothing about them. Plan: `docs/superpowers/plans/2026-12-06-phase-12-campaigns-retry.md`. Number 0010 is reserved for the SMS segment counter.

## Decision
- **D1 A retry round has its own budget; `attempts` is never reset.** `attempts` is the fence of `queue.Record` (ADR-0007 D3): reset to 0, a worker stalled since the first round could match a later claim, and `message_attempts.attempt_no` would repeat. Migration `0005` adds `messages.attempt_base`; a retry sets `attempt_base = attempts`, and both the retry policy (`decide`) and the lease reaper count `attempts - attempt_base`. Each round gets `MAX_ATTEMPTS` sends and backoff restarts.
- **D2 Only a `completed` campaign can be retried** (`POST /campaigns/{id}/retry-failed`, new edge `completed -> sending`). One transaction locks the campaign row, requeues its `failed` rows and reopens it. Other states answer `409 invalid_state`, so of two concurrent calls one requeues and the other is refused. `completed` with nothing failed answers `200 {"requeued":0}`. The completion sweep never matches a `completed` row, so it cannot complete a campaign over rows just requeued.
- **D3 What is requeued:** every `failed` row, permanent failures included (each costs at most one round). `skipped` rows never: consent is not bypassed. The dispatcher checks consent again before every send.
- **D4 The idempotency key does not change.** A send the provider had accepted is replayed, not repeated. If the user's address changed since, the provider sees the same key with another payload and answers 422: the row ends `failed`.
- **D5 The body must be JSON** (`{}`), so a cross-origin page needs a CORS preflight to trigger a resend (ADR-0006 request limits).
- **D6 List:** `GET /campaigns?limit=&before=`, keyset on `(created_at, id)` newest first, `limit` 1..100 (default 20), unknown query keys and bad values `400 invalid_request`, an unknown cursor an empty page. One statement; only the page's messages are counted. The brief is returned whole.
- **D7 Failed view:** `GET /campaigns/{id}/messages/failed?limit=&after=`: message id, user id, channel, tries of the current round, latest outcome code, HTTP status, `ambiguous`, plus `total` and `ambiguous` counts. **No `last_error`:** it can quote the provider's answer, which may repeat the phone or address (`TestFailed_ProviderEchoingContactDataStaysPrivate`). No name or rendered text either. `ambiguous` looks at every attempt of the message, not only the last: an early timeout followed by a clean 500 may still have been delivered.
- **D8 UI:** a `/campaigns` route; failed messages and "Resend failed messages" in the delivery panel, only when the campaign is completed. After a resend the live status drops the old snapshot, reconnects and follows the campaign back to `completed`. The code says "resend": "retry" already means two other things in the frontend.

## Alternatives rejected
Resetting `attempts`; exactly one extra send per retry (no migration, but one 5xx fails it again); retrying while `sending` (the sweep could complete the campaign over requeued rows); choosing single messages; showing or masking `last_error`; offset paging; authentication in this phase (deferred by the owner).

## Known limits
- **The list makes every campaign discoverable.** There is no authentication. Until now an unguessable UUID was all that kept a visitor of the port from another campaign's brief and copy, from approving it and now from resending it. Ports are bound to localhost; do not expose them without authentication.
- **A resend can still deliver twice if the provider forgot the key** (the mock keeps keys in memory; real providers expire them). It concerns messages marked `ambiguous`. Since 12b the sender has to confirm this explicitly, but the confirmation only asks a human: nothing on our side can tell whether the provider will replay or deliver again. `TestResend_ForgetfulProviderDeliversTwiceOnlyAfterConfirmation` shows both halves: an unconfirmed resend queues nothing, a confirmed one reaches a provider without memory and is delivered twice.
- **The round limit bounds how often, not to whom.** Three rounds still send an ambiguous message up to three more times. Who resent and who confirmed is not recorded beyond the attempt rows. Campaigns resent in Phase 12 (before `retry_rounds` existed) start at round 0 with a fresh budget.
- `composer_message_attempts_total` and provider error counts include every round.

## Updated (2026-12-06, Phase 12b)

### Context
Phase 12 let a human resend the failed messages of a `completed` campaign with the same idempotency key. That is safe only while the provider remembers the key. A message whose first send ended `ambiguous` (timeout, lost answer, unusable body, expired lease) may have been delivered; if the provider has forgotten the key, a resend delivers it a second time and breaks "the same person never receives the same message twice". The number of rounds was also unlimited, and an old browser tab could start a round on a campaign that had moved on. The provider contract does not let us close this; this update narrows it. Plan: `docs/superpowers/plans/2026-12-06-phase-12b-retry-hardening.md`.

### Decision
- **D9 Confirmation, enforced on the server.** `POST /campaigns/{id}/retry-failed` takes `{"round": N, "confirm_ambiguous": bool}`. When some failed message has an ambiguous attempt in its history (the predicate of the failed view, `queue.AmbiguousOutcomesSQL`, so an early timeout followed by a clean 500 still counts), a request without `confirm_ambiguous: true` is `409 retry_confirmation_required` and queues nothing. The UI shows a plain warning and a box that must be ticked, but the server decides: a direct API call or an old tab cannot skip it. The gate does **not** prevent double delivery. It makes a human take the risk knowingly.
- **D10 Round counter and limit.** Migration `0007` adds `campaigns.retry_rounds` (default 0, so existing rows stay valid). The request names the round its sender read (the failed page returns `retry_round` and `max_retry_rounds`); another value is `409 retry_round_stale`. `campaign.MaxRetryRounds = 3` is a constant, not configuration: it bounds how often a human can re-trigger sends and nobody should raise it per deployment. Rounds 0, 1 and 2 are accepted; round 3 is `409 retry_limit_reached`. The checks run under the campaign row lock in this order: state (`invalid_state`), stale round, limit, confirmation. The counter moves in the same transaction as the requeue and only when messages were requeued, so a retry with nothing failed costs no round; the limit is checked first, so a campaign with no rounds left answers 409 even then. Of two concurrent resends exactly one moves the counter (`TestRetryFailed_ConcurrentSameRoundCountsOnce`). `round` is required: the Phase 12 body `{}` is now `400 invalid_request`.
- **D11 `all_recipients_skipped` no longer claims what it cannot know.** A message skipped at resend time (consent withdrawn) may have been delivered by an earlier ambiguous attempt. The warning and the `composer_campaigns_all_skipped` gauge now stay silent for a campaign with any ambiguous attempt.
- **D12 UI.** The warning says that a provider that forgot the key may deliver these messages twice and that nothing here can prevent it. The box and the round counter ("Resend round 2 of 3") sit in the failed view; the button closes when all rounds are used. The three new codes show their own sentence and make the view read the list again; only `invalid_state` still means "resent elsewhere".

### Alternatives rejected
- **A warning text only.** A direct API call and an old tab would skip it; the promise "the same person is not messaged twice" would rest on a paragraph.
- **Never resending ambiguous messages.** They probably were not delivered (a timeout is usually only slow), so a permanent block would silently drop messages the owner wants sent, and a safe-by-default exclusion is a product decision that was not made. Kept as an option behind the confirmation if a later phase wants it (out of scope: excluding permanent failures too).
- **An environment variable for the limit.** One more setting, validation test and `.env.example` line for a value that exists to be fixed.
- **Resetting the counter when a round succeeds.** A campaign that keeps failing is exactly the case the cap is for, and a reset would make the cap meaningless.
- **Deriving the round from `attempt_base`.** It is per message and moves with every requeue; the campaign needs its own count.

### Consequences
- The honest limit stays: after a confirmed resend a provider without key memory delivers twice. We narrowed who can cause it (a confirming human, at most three times) and made it visible; we did not remove it.
- e2e runs the gate and the limit only when the stack produces failed and ambiguous messages (`scripts/e2e-smoke.sh` header); otherwise it prints `SKIPPED: <why>` and the Go tests are the proof.
