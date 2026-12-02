# ADR-0004: Segment DSL, validator and SQL compiler

Status: accepted (2026-12-02)

## Context
Claude turns a brief into an audience rule. That output is untrusted: it can be malformed, adversarial (a brief can carry a prompt injection) or just wrong. CLAUDE.md hard rule 1 says LLM output is never executed as SQL and consent filtering is never left to the LLM. Phase 3 builds the path from model JSON to a parameterized query, and the clock that time windows need. Phase 4 will wire the LLM to it.

## Decision
- **JSON tree DSL.** A node is exactly one of `and`, `or` (non-empty arrays), `not`, a field condition (`field`, `op`, `value`), `exists` or `not_exists` (a relation block with `relation`, `within_days`, optional `where`). `Parse` rejects unknown keys, duplicate keys and trailing data.
- **One allowlist table** (`schema_table.go`) names every field, operator, enum value and relation (`users.city|language`, `cart_events.event_type|category`, `orders.total`). It is the only source of SQL identifiers and of the JSON Schema, so the three cannot drift.
- **Cheap rejection first.** Parse checks size (16 KiB) before reading and bracket depth in a token walk before decoding into structs. `Validate` then enforces depth 6, 40 nodes (a relation block and each `where` entry count), `within_days` 1..365, strings up to 64 runes without NUL, `in` lists of 1..20, `where` up to 5, numbers up to 1e9 in magnitude. The validator stops descending once the node budget is spent and caps its error list, so its cost follows the limits, not the input. Errors carry paths (`and[1].exists.within_days`) for the Phase 4 repair attempt, and echo untrusted text cut to 40 runes.
- **Exact key spellings only.** `encoding/json` matches keys case-insensitively and folds some Unicode, so `Value` next to `value` would silently override it. Found in the whole-branch review; the token walk now accepts only the eleven exact keys. Phase 4 should still store and show the rule re-encoded from the parsed `Node`, never the raw model text.
- **Compile is pure and validates again.** `Compile(node, channel, clock) -> {SQL, Args}` never produces SQL from an unvalidated tree. SQL is fixed text plus `$n`; every value, both time bounds and the channel are arguments, with fixed casts (`::numeric`, `::cart_event_type`, `::text[]`). A test removes `$n` and casts and shows that nothing but fixed words and punctuation remains, for the whole injection corpus.
- **Consent is added by the compiler around the whole tree**: `WHERE (<tree>) AND EXISTS (... channel_consents ... status = 'granted')`. An `or`, `not` or "match everyone" rule cannot escape it. An unknown channel is an error, not "no filter".
- **Window semantics.** `within_days = N` means `occurred_at >= now - N*24h AND occurred_at <= now`, inclusive at both ends, fixed 24-hour days in UTC, future events excluded. `now` comes from `clock.Clock` and is read once per compile so both bounds share an instant.
- **Documented simplification.** "Added to cart but did not buy in 30 days" is `exists(cart_events, event_type=added, within 30d) AND not_exists(orders, within 30d)`. It does not model "no order after the cart event".
- **Exact string matching.** `city` and `language` compare exactly as stored. The seed has `Istanbul`; the sample brief says `İstanbul`. Mapping to stored values is Phase 4's job (the prompt and tool schema carry the allowed values).
- **`clock` arrives now**, earlier than ADR-0003 planned, because windows need it. ADR-0003 was corrected.
- **`JSONSchema()`** generates a closed (`additionalProperties: false`) schema from the table for the Phase 4 tool. It is a hint, not the authority.
- **Verified by:** real-Postgres oracle tests (user-ID sets computed in Go from the dataset, both channels), revoked users never selected, exact window boundaries under a fake clock, an injection corpus run on the database, and deliberate mutations (consent neutralised, consent without parentheses, value interpolation, operator check off, `>` for `>=`, upper bound dropped, token walk off, unknown keys allowed, `within_days >= 1` off), each turning specific tests red.

## Alternatives rejected
- **LLM-written SQL, or a SQL parser/allowlist over it:** the attack surface is the whole SQL grammar. The DSL has no way to say anything outside the table.
- **A query-builder dependency:** one more thing to audit; the compiler is about 150 lines.
- **Consent as a DSL field:** the model could omit it. It is not expressible.
- **`now()` inside SQL:** the boundary cannot be tested exactly.
- **Calendar-day windows:** DST and timezone arithmetic for no benefit here.
- **`LIKE`/`ILIKE`/regex operators:** wildcard cost and escaping surface; exact and `in` are enough for the case.
- **Deduplicating identical arguments:** fewer placeholders, but the emission-order numbering is what the grammar test and golden tests rely on.
- **Case/diacritic folding in SQL:** collation-dependent and hides which spelling is stored.

## Consequences
- The schema cannot express depth, node count or which operator suits which field; `Validate` is the authority and Phase 4 must run it on every model answer.
- A rule that validates can still be expensive in aggregate (40 correlated `EXISTS`). Indexes `(user_id, placed_at)` and `(user_id, occurred_at)` serve them; the API should apply a statement timeout (Phase 5).
- `Compile` returns an ID query. Counting is `SELECT count(*) FROM (<sql>) s` at the call site.
- Ambiguous cart semantics (see the simplification) must be repeated in the README limitations.

## Known limits
- `Compile` panics on a nil clock (wiring error, not reachable from model output).
- The seed gives every user both consent rows, so "no consent row means never selected" is verified in review against the database but has no test in the repo.
- Numbers like `1e-400` decode to `0`, and invalid UTF-8 or lone surrogates in strings become U+FFFD, instead of being rejected. No security effect.
