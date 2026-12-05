# ADR-0005: LLM layer, content validation and audit

Status: accepted (2026-12-02)

## Context
Claude turns a brief into an audience rule and into SMS and email copy. Both answers are untrusted input (CLAUDE.md hard rules 1, 2, 4): a brief can carry a prompt injection, a model can return malformed, cut-off, over-long or off-schema text, and nothing in a test may need an API key or the network. Phase 3 left two items for this phase: the sample brief says `İstanbul` while the seed stores `Istanbul` and DSL matching is exact (so a faithful model selects nobody without any error), and the rule must be stored from the parsed tree, not from model text.

## Decision
- **One transport seam, all policy above it.** `llm.Model` has one method (request in, normalized response out). `AnthropicModel` (official Go SDK), `FakeModel` (scripted) and a demo model (`LLM_MODE=mock`, the default) implement it. `llm.Service` owns prompts, parse, validate, the single repair call, stop reasons, streaming events and audit records, so the fake and the real client cannot disagree about policy. What can drift is the transport; one scenario table runs through both (`TestContract_FakeAndAnthropicAgree`) and the real client is tested against `httptest`.
- **Structured output through one tool per job** (`emit_segment` with `segment.JSONSchema()`, `emit_content` with a closed three-string schema). The answer is never used as received: segment `Parse` -> `Validate` -> `CheckCatalog`; content strict decode -> `content.Validate`.
- **D1 `auto` tool choice by default.** The owner asked for forced tool use, but `claude-sonnet-5-5` (the default model) and `claude-opus-5-5` return 400 for `tool_choice` `any`/`tool`. `LLM_TOOL_CHOICE=auto` (default) sends `auto` and the system prompt tells the model to call the tool; a response without a tool call is invalid output and uses the one repair call. `forced` is opt-in for models that accept it (`claude-sonnet-5`, `claude-opus-5`, `claude-haiku-5-5`...); a 400 from a forced request on a model that refuses it is reported as a configuration error naming `LLM_TOOL_CHOICE=auto`. `strict: true` is not used: its JSON Schema subset cannot be verified offline and `Validate` is the authority anyway.
- **D2 no temperature.** `anthropic-sdk-go/v2` has no sampling field and the API rejects `temperature`, `top_p`, `top_k` from API version 2026-10-21. `LLM_EFFORT` replaces the requested setting. Determinism in tests comes from the fake.
- **D3 catalog, not fuzzy matching.** The system prompt lists the real distinct `city`, `language` and cart `category` values from the database (`store.LoadCatalog`); `segment.CheckCatalog` rejects any other value with an error that lists the allowed spellings, which feeds the single repair call. `İstanbul` is therefore a visible error that repair turns into `Istanbul`, or a visible failure. An empty catalog list rejects every value. No silent rewrite of model output.
- **D4 rule storage.** `segment.Marshal(node)` validates, then encodes canonically without HTML escaping; `Service.Segment` returns `RuleJSON` from it and never the model's text. `Parse(Marshal(n)) == n` is tested over a corpus. Probing found two defects, both fixed: `"where": []` re-parsed as `nil`, and `json.Marshal` of an invalid `{"and":[]}` produced `{}`. `Parse` now stores an empty `where` as `nil`; `Marshal` refuses invalid nodes.
- **D5 repair is a fresh single user message** carrying the JSON-quoted brief, the previous tool input (cut to 2000 characters and saying so) and at most 20 error lines of at most 300 characters. At most two model calls per user action, never a loop.
- **D6 terminal stop reasons.** `max_tokens` (and any other unfinished stop) and `refusal` are never parsed, never repaired and never used, even when the cut-off text happens to be valid JSON: `ErrTruncated` / `ErrRefused`, recorded and shown. Repairing a truncation would truncate again.
- **Content.** `{{first_name}}` is the only variable; unknown names, `{{` without `}}`, stray `}}` and `{{}}` are errors. Limits are runes, measured after rendering: SMS 160, subject 80 (email body 5000 as a sanity bound). Validation uses the worst case, `max(longest first name in the audience, fallback)`, where the longest name is a number (`max(char_length(first_name))`), so no user data reaches the model or the package. Render is single pass (a name containing `{{first_name}}` stays literal), turns control characters into spaces, and returns `ErrOverLimit` and no text when the result is over a limit: nothing is ever cut. **D7** an empty or blank value renders as `Müşterimiz` (also counted in the worst case). `content.Validated` can only be built by `Validate`, so approval can require it by type.
- **Control characters in templates.** `Validate` rejects control characters and U+2028/U+2029 in all three templates (newline, CR and tab stay allowed in the email body only), so a prompt-injected subject cannot carry a header-injecting line break. Found by the final review; the rendered-value side is covered by `Sanitize`.
- **No SDK retries.** `NewAnthropicModel` sets `WithMaxRetries(0)`: the SDK's default of 2 retries (also on per-attempt timeouts) would send extra billable requests that the audit table never sees and break the two-calls bound. Retry policy belongs to `Service` (one repair call); a transport retry, if ever wanted, must be configured and audited.
- **Streaming.** `StreamContent` is an `iter.Seq`: cumulative previews (unvalidated, display only), optionally one retry marker (clear the draft), then exactly one `final` (carries `*content.Validated`, the only thing that enables approval) or one `error`. A consumer that leaves cancels the call and no repair call starts.
- **Audit.** Every model call, including provider failures, writes one `llm_calls` row (raw tool input as a string inside a JSON object so malformed text is kept as received, validation errors, repaired flag, tokens, cache tokens, stop reason, latency). The write uses a context detached from cancellation. NUL and invalid UTF-8 cannot live in `jsonb`, so they are replaced and the row says `"sanitized": true`. **D8** a recorder failure fails the call: an unaudited call must not look successful. Migration 0002 adds `stop_reason`, `cache_read_tokens`, `cache_creation_tokens`.
- **Prompt caching.** One `cache_control` breakpoint on the last system block caches the tool schema, the static prompt and the catalog; the brief comes after it. Whether the prefix reaches the model's minimum cacheable length is checked in the live test through `cache_read_tokens`.
- **Configuration** from the environment only: `LLM_MODE` (`mock` default), `ANTHROPIC_API_KEY`, `LLM_MODEL` (`claude-sonnet-5-5`), `LLM_MAX_TOKENS` (8192, also covers thinking tokens), `LLM_EFFORT` (`medium`), `LLM_TOOL_CHOICE` (`auto`), `LLM_TIMEOUT_SECONDS` (60). The key is redacted by `String`, `GoString` and `LogValue` and never appears in errors or records.
- **New dependency** `github.com/anthropics/anthropic-sdk-go/v2` v2.17.0, with indirect modules (OpenTelemetry API, gjson/sjson/match/pretty, yaml, invopop/jsonschema and a few helpers). Chosen over raw `net/http` because it carries retries, SSE parsing, typed request/response structs and API drift fixes, which are the parts most likely to be wrong when hand written; the cost is a larger module graph.

## Contract for Phase 5: an empty audience
A rule that validates can match nobody (a catalog value with no users, a window with no events). That is a valid result, not an error, so it must not look like success:
- the API returns `warnings` next to the audience size; `segment.AudienceWarnings(size)` gives `["empty_audience"]` for 0;
- the UI shows the warning and does not offer approval silently;
- `CheckCatalog` already removes the most common cause (a spelling that matches nobody); it needs `store.LoadCatalog` called per request or cached with a short TTL, converted with `segment.Catalog(c)`.
Phase 5 must also supply `content.WorstCase{MaxFirstNameRunes}` from `SELECT max(char_length(first_name))` over the audience and call `Validated.Render` per recipient at enqueue time; `ErrOverLimit` there means the message is not queued and the campaign reports it.

## Alternatives rejected
- **Forced tool choice with a model switch** just to keep forcing: pins the product to a previous model generation. **`strict: true` tools:** unverifiable offline.
- **Fuzzy or Unicode-folding city match in the compiler (option c)** or **rewriting the seed to Turkish spellings (b):** the first hides what was approved and is collation dependent (ADR-0004), the second changes data to fit one brief.
- **Replaying the assistant turn for repair:** needs thinking and tool_use history rules; a fresh message works for every model.
- **Trusting the SDK accumulator for tool text:** it parses partial JSON; the transport keeps the exact text received so truncation is auditable.
- **Log-and-continue on recorder errors:** hides audit gaps.
- **Temperature from config:** the API no longer accepts it.

## Consequences
- The mock default means the stack runs without a key; the demo model ignores the brief.
- Prompt quality against the real model is unmeasured here (no key in the build environment); `go test -tags live -run Live ./internal/llm` is the manual check, and `make test` never passes `-tags`.
- Two model calls per user action is the cost ceiling; the model's `max_tokens` budget must cover thinking tokens or answers will end as `ErrTruncated`.

## Known limits
- Length is measured in runes, not grapheme clusters or GSM-7/UCS-2 segments (design doc limitation); `e` plus a combining accent counts as two.
- Validation errors cross the repair loop as text, so the final error wraps `ErrInvalidOutput` and not `content.ErrOverLimit`; the message still names the limit.
- `strict: true` and forced tool choice were not exercised against the live API; preserved-thinking behavior is untested live.
- A prompt shorter than the model's minimum cacheable prefix is silently not cached.
- `Sanitize` maps only Unicode control characters; bidi overrides (U+202A-202E, U+2066-2069), U+2028/U+2029 and zero-width characters in a first name are not replaced (deferred).
- Catalog values go into the system prompt unquoted and uncapped; safe for the seeded data, but customer-entered cities would need quoting and a cap (deferred).
- `pause_turn`, `model_context_window_exceeded` and other unknown stop reasons are terminal as intended, but surface as the truncation error text; the audit row has the real reason (deferred).
- A catalog with more than a few hundred values per field would make the prompt large; the seed has 15 cities.
- Live, `claude-haiku-5-5` wrapped the rule as `{"node": {...}}` on its first attempt in 3 of 3 runs (`Parse` rejected it, the repair call unwrapped it). The `$defs` entry and the prompt called the rule a "node", so both now say "rule" and the prompt states that the input is the rule itself. Measured after the change: the wrapper key becomes `"rule"` in 2 of 8 first attempts, so the rename lowers but does not remove the repair rate on haiku (`claude-sonnet-5-5`, the default, passed first time in 3 of 3 runs before). The parser keeps rejecting any wrapper: no silent unwrapping (hard rule 1). Cache read/write still behave (`cache_write` once, then `cache_read` 2044).

## Updated (2026-12-03)
- The manual live run has happened since (Phases 4-5, and again on 2026-12-03). Latest `claude-haiku-5-5` sample: 3 of 11 first segment answers wrapped the rule, 2 repaired, 1 failed visibly (a brief the DSL cannot express); no truncation. The statement above that the real model was unmeasured is out of date; it is still only sampled, not evaluated.

## Updated (2026-12-06)
- Streaming requests set `eager_input_streaming`; the segment tool also accepts `unsupported` ([ADR-0009](0009-real-model-eval-and-strict.md)). The "closest listed value" instruction is gone. The model has since been evaluated, not only sampled.
