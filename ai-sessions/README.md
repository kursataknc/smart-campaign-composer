# AI sessions

Scrubbed exports of the Claude sessions used to build this project, one per phase. Run `make scrub-sessions` before committing.

For each session: what the goal was, what the AI proposed, and how the output was verified, changed or rejected.

| Session | Goal | AI proposed | Verified / changed / rejected |
|---|---|---|---|
| `00-planning.md` | Scope, stack, architecture, plan | Go + Postgres queue, JSON DSL for segments, schema, phase order | Owner chose Go over PHP after trade-off table; confirmed Postgres queue; required JSON DSL + whitelist validator + all external services behind interfaces |
