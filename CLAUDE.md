# Smart Campaign Composer

Turns a marketer's natural-language brief into an audience segment plus SMS and email copy using Claude, asks a human to approve, sends through a rate-limited Postgres-backed queue to a mock provider, and shows live delivery status. Case spec: `docs/CASE.md`. Plan and decisions: `docs/adr/`, `DECISIONS.md`.

Conversation with the owner is in Turkish. Code, comments, commit messages, README and DECISIONS are in English.

## Commands
- `make up`: full stack via docker compose (postgres, seed, mock provider, server, frontend); `make down` stops it **and deletes the database volume** (`docker compose stop` keeps it)
- `make test`: script, backend (`-count=1`, `-race` when a C compiler works) and frontend tests; no API key needed
- `make test-proxy`: the nginx image (SSE, limits, headers, recreated backend); `make e2e`: full flow against the running stack
- `make e2e-browser`: Playwright flows in Chromium (`e2e/`) against **its own** compose project `composer-e2e` with its own ports; never the dev stack, never `make down`; `E2E_REPEAT=N`, `E2E_KEEP=1`, `E2E_GREP=...`
- `make eval-live EVAL_OUT=<new file>`: real-model evaluation (billed, capped; never in CI; only with the owner's approval)
- `make seed`: reseed fake users
- `make scrub-sessions`: scan `ai-sessions/` for secrets/PII (must be clean before commit)
- Makefile must stay GNU Make 3.81 compatible (macOS).
- Host ports come from the environment or `.env` (`scripts/env-get.sh`); never hardcode them in compose, Make or scripts.

## Layout (monorepo)
- `backend/` Go: `cmd/{server,mockprovider,seed}`, `internal/{llm,segment,content,campaign,queue,dispatch,provider,store,api,metrics,clock,config,seeddata,testdb}`, `migrations/`, `testdata/`
- `frontend/` Vue 3 + Vite + TypeScript + Pinia + vitest; `nginx/` serves the build and proxies `/api/`
- `e2e/` Playwright package (own lockfile; not in the frontend image or `make test`)
- `scripts/` shell checks (scrub, config, proxy, e2e); `.github/workflows/ci.yml` runs them in CI
- `docs/adr/` one short ADR per significant decision; `ai-sessions/` scrubbed session exports + `README.md` index

## Hard rules
1. LLM output is never executed as SQL. Claude emits a JSON DSL; the backend validates it against an allowlist and compiles it to parameterized SQL. Channel consent filtering is added by the compiler, never by the LLM.
2. Every external dependency (LLM, SMS/email provider, clock) sits behind an interface with a real and a fake implementation. Tests use fakes; no test may need `ANTHROPIC_API_KEY` or network.
3. The database is NOT mocked. Queue, idempotency and `SKIP LOCKED` behavior are tested against real Postgres.
4. Never silently truncate content. Limits: SMS body <= 160 runes, email subject <= 80, measured after rendering `{{variables}}`. Over limit means regenerate once, then surface an error.
5. Same person never receives the same message twice: `UNIQUE(campaign_id, user_id, channel)` plus an idempotency key sent to the provider. Consent is re-checked at send time.
6. No secrets in git. `.env` is ignored; `.env.example` is the contract.

## Working agreements
- TDD: failing test first for segment, content, queue, llm logic. Run the relevant tests and show output before claiming done.
- Quiet test output: `go test ./... 2>&1 | tail -30`.
- One phase per session. Continuity lives in files (this file, ADRs, the implementation plan), not chat history.
- Every notable decision gets a short ADR (context, decision, rejected alternatives) and a line in `DECISIONS.md`. Update README architecture at the end of each phase.
- Record in `ai-sessions/README.md` what the AI proposed and how it was verified, changed or rejected.

## Commits
Conventional Commits, atomic, build never broken. Types: feat, fix, test, docs, refactor, chore, ci. Scopes: llm, segment, content, queue, dispatch, provider, store, seed, api, web, docker, docs, ci. Body explains why; reference the ADR when a decision is involved. Claude may commit on its own once checks pass (relevant tests, `make scrub-sessions`, no secrets staged, `git diff --cached` reviewed). Stage explicit paths, never `git add -A`. Never rewrite or revert history, never amend published commits, never push without the owner's approval; announce each commit's purpose in the conversation. End commits with:
`Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`
