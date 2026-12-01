# ADR-0003: Mock provider, provider interface and idempotency

Status: accepted (2026-12-02)

## Context
The dispatcher (Phase 6) must send through an external SMS/email provider that can fail in every way the spec lists: 5xx, 429 with `Retry-After`, slow responses and timeouts. The hardest case is the ambiguous one: the provider accepted the send but the client never saw the answer. A retry then must not send a second message. Hard rules 2 and 5 require the provider behind an interface with a fake, and an idempotency key on every send. Tests must be deterministic and need no network beyond loopback.

## Decision
- **`provider.Sender`** is the only seam: `Send(ctx, Message) (Result, error)`. `Message.Validate` is the one validation path (unknown channel, empty recipient or body, subject on SMS, empty idempotency key) and runs before any network call.
- **Error classes map the spec's retry policy:** `KindRateLimited` (429, carries `RetryAfter`), `KindTransient` (5xx, client timeout, network, unusable 2xx body), `KindPermanent` (other 4xx, including 422). A caller's own cancellation or deadline is returned as a context error, never as a provider error.
- **Timeouts are classified by `ctx.Err()`**, not by `errors.Is(err, DeadlineExceeded)`, because that is true for both the client timeout and the caller's deadline.
- **`Retry-After` is integer seconds only**, clamped to 5 minutes in seconds before the conversion to `time.Duration` (a value like `9223372036854775807` would otherwise overflow to a negative duration). Missing, negative, zero or non-numeric means 0: the dispatcher falls back to its own backoff.
- **Fault injection is a pure function of `(seed, idempotency key, attempt number)`** with an unambiguous encoding (fixed-width seed and attempt, length-prefixed key). The same retries see the same faults however concurrent requests interleave. Rates come from `MOCK_*` env variables; `Rates.Validate` is the single home of the bounds rule and the config loader calls it.
- **The mock records an accepted send before a delay fault sleeps.** A client that times out has therefore really caused a send, and its retry with the same key gets the first result (`Idempotent-Replay: true`) instead of a second send. Replays bypass fault injection.
- **429 and 5xx faults record nothing**; failed attempts only advance the per-key attempt counter. A retry can then succeed, and a failed attempt does not pin a payload. The same key with a different payload after an accepted send is 422.
- **No lock is held across `Sleep`** so delayed requests never serialize each other. `Sleep` is an injected function; a `clock` package arrives in Phase 6, and because `Sleep` is injected hard rule 2 is not violated in the meantime.
- **`Fake` has the same idempotency semantics** and one contract suite runs against both the fake and the HTTP sender talking to the mock.
- The mock exposes `/healthz` and `/stats` (unique accepted sends per channel, replays, injected faults) so Phase 6 tests can assert "exactly N unique sends".

## Alternatives rejected
- **One shared `math/rand` stream for faults:** the sequence would depend on request arrival order, so concurrent runs would not be reproducible.
- **Caching failures under the idempotency key:** a retry would replay the 5xx forever and could never succeed.
- **A global rate limiter in the mock:** the 100 msg/s budget belongs to the dispatcher; the mock's 429s are injected faults.
- **Mock logic only inside `httptest` helpers:** there would be no real binary to run in compose or to demo.
- **A `clock` package now:** Phase 6 scope; an injected `Sleep` is enough here.
- **Classifying timeouts with `errors.Is(err, context.DeadlineExceeded)`:** cannot tell a client timeout from a caller deadline.

## Consequences
- The idempotency table is in memory and unbounded, which is acceptable for a mock; a restarted mock forgets its keys.
- **Phase 6:** the dispatcher must treat 422 (`KindPermanent`) as a permanent failure, not retry it, and must cap its own backoff using `RetryAfter` (already clamped to 5 minutes).
- The provider does not validate message length: SMS (160 runes) and email subject (80) limits stay with content generation (hard rule 4).
- A `2xx` with an unusable body is treated as transient, since the send may have been accepted and a keyed retry is safe.
