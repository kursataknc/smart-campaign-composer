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
- **A retry can deliver twice if the provider forgot the key** (the mock keeps keys in memory; real providers expire them). It concerns messages marked `ambiguous`; the UI says how many.
- There is no limit on the number of retry rounds, and who retried when is not recorded beyond the attempt rows.
- `composer_message_attempts_total` and provider error counts include every round.
