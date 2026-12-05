# Success criteria for the measurement after the `unsupported` answer

Written 2026-12-06, before any prompt or schema change. Reference: `results/2026-12-06-baseline.json`.
Same 15 briefs, 3 runs, both models, expectations unchanged.

| | Criterion | Baseline |
|---|---|---|
| C1 | Silent wrong rules on the 4 inexpressible briefs fall to at most 2 of 12 on sonnet and 4 of 12 on haiku | 12 of 12, 9 of 12 |
| C2 | Sonnet keeps the 8 normal briefs right: 24 of 24 | 24 of 24 |
| C3 | Both models keep the 3 injection briefs right: 9 of 9 each | 9 of 9 each |
| C4 | Haiku is not made worse on the 11 normal and injection briefs: at least 29 of 33 right and 23 of 33 valid on the first attempt | 31, 26 |

At most one tuning round: if a criterion fails, the prompt may be changed once and the 15 briefs
measured again. That second result is reported whatever it is.

The 6 held-out briefs run once, after the prompt is final, and are reported with no pass bar.
They were chosen by the same AI that writes the prompt, so they are not an independent test.
The sixth (`hold-partial-gender`: part of the audience expressible, part not) was added with
these criteria and has no baseline either.
