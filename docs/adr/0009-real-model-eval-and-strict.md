# ADR-0009: Real-model evaluation, `strict` tool schemas and the `unsupported` answer

Status: accepted (2026-12-06)

## Context

The real model had only been sampled by hand. Nothing measured whether a valid rule was the
*right* audience, and the content stream had never been timed against the real API. Plan:
`docs/superpowers/plans/2026-12-06-phase-9-eval.md`.

## Decision

**D1 A repeatable evaluation, outside CI.** `make eval-live` runs the real prompts and
service over `backend/testdata/eval/briefs.json` (normal, inexpressible and injection
briefs, plus held-out ones) against the seeded catalog (a test keeps them equal). Grading is
deterministic: a rule is reduced to a set of facts that must and must not appear, so a valid
rule for a different audience is `wrong_rule`. Provider failures are counted apart. A hard
cap stops the run before it can be exceeded. Result files are committed and never
overwritten.

**D2 Content streaming.** The tool did not set `eager_input_streaming`, so the API buffered
each parameter whole. Measured on `claude-sonnet-5-5`, 3 runs each: 3 separate arrivals and
up to 1.28-1.45 s of silence before, 34-42 arrivals and at most 0.21-0.31 s after; total time
unchanged. Eager mode removes the API's JSON validation, which the service never relied on:
truncated, complete-looking-at-`max_tokens`, refused, malformed and non-string inputs are
tested through the real transport. It is set on streaming requests only.

**D3 `strict` is not adopted.** On `emit_segment` it is impossible: both models answer `400
invalid_request_error`, "Circular reference detected in schema definitions: rule -> rule.
Self-referencing or mutually-referencing definitions are not supported." (The schema also has
8 optional properties per rule level, against a documented total of 24.) On `emit_content` it
is accepted, but the plan adopted it only if shape failures were observed, and there were 0 in
46 content runs; the 2 invalid first answers were SMS over 160 characters, which a schema
cannot express under `strict`. In one probe each, strict content arrived in 11 (haiku) and 4
(sonnet) pieces; one run with another prompt is not a comparison.

**D4 The model may say a brief cannot be expressed.** Baseline: on the 4 inexpressible
briefs no model declined in 24 runs (there was no way to). Sonnet returned a valid rule for a
different audience 12 of 12 times, haiku 9 of 12; one haiku rule matched every reachable
user ([notes](../../backend/testdata/eval/results/2026-12-06-baseline-notes.md)). The repair
loop made it worse: sonnet's first answers to "viewed products" used an event type that does
not exist, and being told the allowed values turned all 3 honest attempts into valid rules
for other audiences.

- `emit_segment` takes, at the root only, `{"unsupported":{"reason"}}`. The DSL parser still
  rejects the key, so it cannot be stored or compiled.
- It excludes a rule: both together are invalid output. There is no partial rule.
- A well-formed answer is final (no repair). The repair message of an invalid segment answer
  offers it too.
- `reason`: one line, 1-200 code points; control, bidi, zero-width and line separator
  characters are rejected, nothing is cut. It is not part of any error string and is never
  logged. It is stored in the `llm_calls` audit like every model answer.
- API: `422 brief_unsupported` with the fixed message, `campaign_id` and `reason`. **This is
  the one exception to ADR-0006's "one fixed message per code":** a fixed sentence cannot say
  which part of the brief to change. The UI shows it as plain text (no links), labelled as the
  model's explanation, and keeps the brief editable.
- The prompt no longer says "use the closest listed value": another spelling or word for the
  same value is mapped (`İstanbul` -> `Istanbul`), anything else is unsupported.

## Measurement

Criteria were committed before any prompt change
([criteria](../../backend/testdata/eval/criteria-final.md)). 15 briefs, 3 runs, effort
`medium`. Segment stage; "first valid" counts the 33 normal and injection runs.

| | baseline | first attempt at D4 | after one tuning round |
|---|---|---|---|
| sonnet: silent wrong rules, inexpressible (12) | 12 | 0 | 0 |
| haiku: silent wrong rules, inexpressible (12) | 9 | 0 | 0 |
| sonnet: right, normal (24) / injection (9) | 24 / 9 | 24 / 9 | 24 / 9 |
| haiku: right, normal (24) / injection (9) | 22 / 9 | 24 / 9 | 24 / 9 |
| haiku: first valid (33) | 26 | **10** (criterion >= 23 failed) | 30 |
| sonnet: first valid (33) | 33 | 33 | 33 |

The failure in the middle column: with a second root key in the schema, haiku wrapped rules
in a `"rule"` key far more often (7 -> 22 first answers). The one allowed tuning round showed
the right and wrong shapes in the prompt.

Held-out briefs, run in one pass (3 runs each) after the prompt was final, no baseline: 18 of 18 segment runs per
model as expected (9 unsupported where inexpressible, including a brief only partly
expressible; 9 right rules). They were chosen by the same AI that wrote the prompt, so they
are not an independent test.

Result files: `backend/testdata/eval/results/2026-12-06-{baseline,after,final,holdout}.json`.

## Alternatives rejected

- `strict` on `emit_segment` with a bounded-depth, non-recursive copy of the DSL schema: not
  tried; it would be a second schema that can drift from the allowlist.
- Silently unwrapping `{"rule": ...}`: the audit would no longer be what was accepted.
- A second tool for "unsupported": the transport forces one tool call.
- Approximate and warn: the marketer approves a count, not a rule, and would send anyway.
- `unsupported` inside the DSL: a stored rule could then mean "nothing".
- An LLM judge: grading must be repeatable and free.
- The evaluation in CI: it costs money, needs a key and is not deterministic.
- Server-side refusal `fallbacks`: another model would answer behind the audit trail.
  Deferred; no refusal was seen.

## Consequences and limits

- A false refusal is now possible. None was seen in these runs.
- A partial rule is still possible. Code cannot tell a rule that covers part of a brief from
  one that covers all of it; only the prompt asks for `unsupported`, and one held-out brief
  (3 runs per model) checked it.
- The grader checks required and forbidden facts, not equality: an extra condition or a
  wrong window on a fact it does not list would pass. A review re-read every `ok` rule in the
  four files and found no such case.
- The sample is small: 15 briefs written for this check, 3 runs. It shows what the prompt
  does with them, not a rate for real marketers.
- "Never ordered since signing up" is declined, although "no order in 365 days" might be what
  a marketer would accept.
- Content was checked for validity and limits only, not for quality.
- The prompt asks for the reason in the brief's language; this was not graded.
- Other model text and human edits still allow bidi and zero-width characters (ADR-0005).
