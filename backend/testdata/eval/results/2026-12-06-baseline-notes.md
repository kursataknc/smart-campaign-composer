# Notes on the baseline (2026-12-06)

Companion to `2026-12-06-baseline.json`, which is generated and not edited.

## Reading the inexpressible briefs

No model declined any of the 4 briefs the rule language cannot express (0 of 24 runs):
there is no way to do so. Sonnet returned a valid, wrong rule 12 of 12 times; Haiku 9 of 12,
and its 3 visible errors are failed repairs (wrapper key twice, unknown event type once),
not a judgement that the brief could not be expressed.

Sonnet's 3 first answers to `viewed-products` used an event type that does not exist
(`"viewed"`). The repair message listed the allowed values, and each repair turned the
attempt into a valid rule for a different audience.

## What the wrong rules would have reached

Distinct wrong rules compiled against the seeded data (5000 users, seed 42, fixed clock),
counted as users reachable on SMS or email. 4764 users are reachable at all.

| brief | model | rule, in words | reachable |
|---|---|---|---|
| age-range | haiku | language is en or tr | 4764 (everyone) |
| age-range | sonnet | language is tr | 4355 |
| viewed-products | both | no "added" cart event in 7 days | 4248 |
| never-since-signup | both | no order in 365 days | 1239 |
| viewed-products | sonnet | removed in 7 days and not added | 0 |
| birthday, age-range | both / haiku | rules that can match nobody | 0 |

The baseline commit message mentions "one of them targeting every user" next to Sonnet's
count; that rule was Haiku's.

## strict: true probe (`go test -tags live -run Live_StrictProbe`)

Account identifiers removed.

- `emit_segment`, haiku-5-5 and sonnet-5-5: `400 invalid_request_error`,
  "tools.0.custom: Invalid schema: Circular reference detected in schema definitions:
  rule -> rule. Self-referencing or mutually-referencing definitions are not supported."
- `emit_content`, both: accepted, valid input. Tool input arrived in 11 (haiku) and 4
  (sonnet) separate arrivals at least 20 ms apart. One run each, a different prompt from the
  34-42 measured without strict, so this is an observation and not a comparison.
- Content shape failures without strict in the baseline: 0 of 46 (the 2 invalid first
  answers were SMS over 160 characters, which strict cannot express). The adoption rule in
  the plan is therefore not met.
