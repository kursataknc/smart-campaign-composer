# Phase 8: Integration, documentation, CI and delivery rehearsal

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:executing-plans (the owner chose **Native**). Execution starts only after the owner approves this plan.

**Goal:** An evaluator clones the repository, runs it within five minutes without an API key, and understands what was built and why by reading it.

**Architecture:** No new features. Rehearse delivery from a clean clone, fix what breaks (test first), prove the real-LLM path once, make `make test` and CI uncached and race-checked, then rewrite the documents from measured facts.

**Tech Stack:** unchanged (Go 1.27, Postgres 17, Vue 3, nginx 1.27, Docker Compose, GNU Make 3.81, GitHub Actions).

**Spec:** `docs/CASE.md` (deliverables and scoring), `docs/superpowers/specs/2026-12-02-smart-campaign-composer-design.md`, the owner's Phase 8 brief.

## Global Constraints
- Branch `feat/phase-8-delivery` from `main` (b96d0bd). No remote, no push, no history rewrite. Conventional Commits, explicit paths, `make scrub-sessions` and `git diff --cached` before every commit.
- No new features. A real bug gets its own `fix(...)` commit with a test seen RED first.
- Test evidence is always uncached and race-checked (`-count=1 -race`). A `(cached)` line proves nothing.
- The API key is never printed: no `cat .env`, no `docker compose config`, no `docker inspect`, no `env` inside a container.
- The dev database volume is not deleted: stacks are stopped with `docker compose stop`, never `make down` (it runs `down -v`) in the working tree.
- Documents are English; claims in README come from a command run in this phase.

## Review Focus
1. A machine that is not this one: a port already in use (Postgres on 5432 is the likeliest), Node older than jsdom 31 needs (`^22.22.2 || ^24.15 || >=26`), Linux `sh` (dash) and GNU Make 4.
2. Switching to real mode on a running stack: `docker compose up -d` recreates `server`, nginx may keep the old IP and answer 502 (ADR-0008 known limit).
3. A cold start: empty volume, no module or npm cache, images not built.
4. A README command or number that no longer matches the program.
5. An unproven claim (offline tests, CI, rate figures) stated as proven.

## Decisions to confirm
- **D1 Host ports become overridable** like `FRONTEND_PORT`: `POSTGRES_PORT=5432`, `SERVER_PORT=8080`, `MOCK_PORT=9090`, `POSTGRES_TEST_PORT=5433` (defaults unchanged, container ports unchanged; `make seed`, `make test-backend`, `make e2e` follow them). This is configuration, not a feature.
- **D2 `make test` runs `go test -count=1 -race`**, overridable with `GOTESTFLAGS`. `-race` needs cgo and a C compiler on the host (present with Xcode tools on macOS, `build-essential` on Linux); README lists it.
- **D3 Prerequisites are stated, not hidden:** `docker compose up` needs Docker + Compose only; `make test` also needs Go 1.27, Node (the range above, added as `engines` in `package.json`) and a C compiler. "No network" means the tests themselves; the first install downloads dependencies.
- **D4 Real-LLM budget:** one full flow (brief -> content -> approve) plus 10 create-only calls to measure the repair rate on `claude-haiku-5-5`, `LLM_MAX_TOKENS=2048`. Expected a few cents; cost is computed from the audited tokens and reported.
- **D5 `actionlint`** runs from the `rhysd/actionlint` Docker image (an image download from Docker Hub). Rejecting it leaves a YAML parse check only.
- **D6 LICENSE (owner's call, no file until answered):** (a) MIT, recommended if you want reviewers free to run and reuse it; (b) none (all rights reserved, usual for a case study you do not want reused).

## Owner approval (applied)
D1 yes: defaults unchanged; `.env.example`, README and the scripts read the same variables. D2 yes: `-count=1` always; without a C compiler `make test` does not fail but skips `-race` with a visible warning; CI requires `-race`. D3 yes: the Node floor is also in `package.json` `engines`. D4 yes: README says "10 samples". D5 yes: pinned image version. D6 (b): no LICENSE. Added: the nginx stale-upstream 502 is **fixed**, not documented (resolver 127.0.0.11 + variable `proxy_pass`), RED first: after the server is recreated `/api` works without restarting the frontend; the SSE proxy test stays green. This supersedes "If confirmed" in Task 2.

## Where results are recorded
`.superpowers/sdd/2026-12-03-phase-8-delivery/progress.md` (ledger) and `rehearsal-{1,2}.log` beside it: each command, its output tail and its duration. README gets the summary.

## Tasks

### Task 1: Clean-clone rehearsal, round 1 (find the bugs)
- [ ] Stop the working-tree stack and `postgres-test` (`docker compose --profile test stop`); `lsof` shows 5432, 5433, 8080, 8081, 9090 free.
- [ ] `git clone` the branch into `<scratchpad>/rehearsal/composer-clean` (a different directory name, so Compose cannot reuse `insiderone_pgdata`); `docker volume ls` shows no `composer-clean_pgdata` before the start.
- [ ] Fresh caches: `GOMODCACHE`, `GOCACHE`, `npm_config_cache` point to empty directories.
- [ ] `cp .env.example .env`; `docker compose build --pull --no-cache` (timed); `docker compose up -d --wait` (timed). Expected: postgres, mockprovider, server, frontend healthy, seed exited 0, a **new** volume, seed log says it seeded.
- [ ] `curl` `/healthz` (8080, and 8081 `/api/healthz`), `/metrics`, the UI page; one browser pass; `make e2e` (brief -> stream -> approve -> completed, mock `/stats` unique sends equal sent rows).
- [ ] `make test` (timed, from empty caches, no `ANTHROPIC_API_KEY` in the environment); `make test-proxy` (timed).
- [ ] Offline proof and Linux check: on an `--internal` Docker network (no route out), run the Go tests in `golang:1.27` against a Postgres container and the vitest suite in `node:22`, with dependencies pre-installed into the mounted caches; run `scripts/test-scrub.sh` under Debian `sh` and GNU Make 4.
- [ ] Switch-mode path: change a server variable, `docker compose up -d`, `curl 8081/api/healthz`. Expected 200; a 502 confirms Review Focus 2.
- [ ] `docker compose down -v` **inside the clone only** (its own volume), then record versions: `docker --version`, `docker compose version`, `go version`, `node -v`, `make --version`, OS.

### Task 2: Fix what the rehearsal found (one commit per bug, RED first)
- [ ] Ports (D1): RED = the stack fails to start while a throwaway container holds 5432; GREEN = starts with `POSTGRES_PORT=15432` and `make e2e` passes with overridden ports. `.env.example` documents all four.
- [ ] If confirmed, nginx stale upstream: RED = new check in `scripts/test-proxy-sse.sh` (recreate the fake upstream with a new IP, expect 200); GREEN = `resolver 127.0.0.11 valid=10s` with a variable `proxy_pass` that still strips `/api/`.
- [ ] `engines` in `frontend/package.json` (+ `.npmrc engine-strict=true` so an old Node fails with a clear message); RED/GREEN shown in a `node:20` container.
- [ ] Any other finding, same shape. Anything too large is written into README "Known limits" instead and reported.

### Task 3: Real-LLM path
- [ ] From the working tree, shell overrides only (`.env` untouched, key read from `.env` by Compose): `LLM_MODE=anthropic LLM_MODEL=claude-haiku-5-5 LLM_MAX_TOKENS=2048 docker compose up -d --wait`.
- [ ] One full flow through the proxy (`make e2e`), then 10 create-only briefs (D4).
- [ ] Read `llm_calls` by SQL: calls, `repaired` count, wrapper/stringified-array causes from `validation_errors`, `stop_reason`, input/output/cache tokens, latency. Truncations or failures are reported as they happened.
- [ ] Restart in mock mode. `.env.example`: a three-line "how to enable real mode". README "LLM" section gets the numbers and the computed cost.
- [ ] Check server logs of the run for the key prefix (count only, expected 0).

### Task 4: Test targets and CI
- [ ] `Makefile` (D2): `GOTESTFLAGS ?= -count=1 -race`; `help` lists every target including that `down` deletes the database volume; stale comments removed. Verify: `make test` output has no `(cached)`; the real-time rate test passes under `-race` (its numbers recorded). GNU Make 3.81 checked locally, 4.x in a container.
- [ ] `.github/workflows/ci.yml`, on `push` and `pull_request`, no secrets:
  - `backend`: `postgres:17-alpine` service, `setup-go` with `go-version-file: backend/go.mod`, `gofmt -l` empty, `go vet ./...` and `go vet -tags live ./...` (compiles the live test, never runs it), `go test -race -count=1 ./...` with `TEST_DATABASE_URL` for the service.
  - `frontend`: Node 24, `npm ci`, `npm run typecheck`, `npm test`, `npm run build`.
  - `scripts`: `sh scripts/test-scrub.sh`, `sh scripts/scrub-sessions.sh` (no `.scrub-extra` on a runner: personal patterns are checked locally only).
  - `compose`: `docker compose build`, `up -d --wait`, `make e2e`, `make test-proxy`.
- [ ] Prove locally: `actionlint` (D5); run every step's commands by hand from the clean clone. Record **"not run on a GitHub runner: the repository has no remote yet"** in README. Commit `ci: ...`.

### Task 5: Repository hygiene and final quality pass
- [ ] `git ls-files` review: remove the stray `frontend/.gitkeep`; confirm no `.env`, `.omc`, `.remember`, `.superpowers`, `.DS_Store`, `*.log` tracked and each is ignored. Largest files listed.
- [ ] History scan, results written to the ledger. Already seen at planning: the only `sk-ant-api03-A` hit is the fake fixture in `scripts/test-scrub.sh`; the only `/Users/` path is that file's `/Users/jane`; `.scrub-extra` patterns match only commit `Author:` lines (GitHub noreply address). Add password and generic-token patterns.
- [ ] Commit log: all Conventional or `Merge Phase N`.
- [ ] `go mod tidy -diff` empty, `gofmt -l`, `go vet`, `npm ls`, unused npm dependencies, dead code (`go run golang.org/x/tools/cmd/deadcode@latest -test ./...` if the download is acceptable under D5, otherwise by reference search), TODO/FIXME, stale "Phase N" comments in code that no longer help (`config.go` still calls itself the Phase 1 subset), error message language.
- [ ] Triage every ADR "Known limits" entry: list those whose effect is Important for an evaluator or user, fix the small cheap ones (RED first), put the rest in README. Candidates: content stream ignores shutdown (exit 1), listener bind failure order, no Host/Origin check with a real key.
- [ ] `CLAUDE.md`: commands (`test-proxy`, `e2e`, `frontend-install`, `down` deletes data) and layout (`metrics`, `content`, `scripts/`, `frontend/nginx`, `.github/`) match reality.

### Task 6: Documents
- [ ] **README.md**, rewritten in this order: summary; five-minute run (prerequisites, mock, real LLM, ports); two-minute evaluator tour (sample brief, audience range **taken from the rehearsal**, what to look at, curl calls, `/healthz`, `/metrics`, mock `/stats`); mermaid architecture and flow diagrams; screenshots; reliability guarantees, each with the test names that prove it (found with `go test -list`, not from memory) and the measured rate; the untrusted-LLM chain (DSL -> allowlist -> parameterized SQL, validation, one repair, limits, no silent truncation); LLM section with Task 3 numbers; testing strategy (`make test`, `make test-proxy`, `make e2e`, why the database is real); project layout; configuration table of every variable; known limits and out of scope with ADR links (single dispatcher, in-process limiter, code points are not GSM-7/UCS-2 segments, no cross-campaign content dedupe, no campaign list, no authentication, deferred minors); "With more time"; verified-from-a-clean-clone note; docs index. No "so far", "target", "Not built yet" or "Phase N" headings.
- [ ] Run every command that appears in README, in order, in the rehearsal 2 clone.
- [ ] **DECISIONS.md:** one short line per ADR (0001-0008), seed-safety kept as its own line, throughput ceiling and limits stated; "Entries are added as each phase lands" removed.
- [ ] **ADR consistency scan.** History is not rewritten; add `Updated by:` / `Superseded by:` notes where later work changed a statement: 0001 (ceiling "to be stated in DECISIONS.md"), 0002 (150-250 matches vs the measured figure), 0003 (clock, Phase 6 obligations now met, known limits resolved), 0005 (live run later happened; Phase 5 and 8 numbers), 0006 ("nothing is sent yet", dispatcher notes), 0008 (test count, nginx resolver if fixed), 0009 not needed unless CI introduces a decision (then a short ADR-0009 for CI + delivery).
- [ ] **ai-sessions/README.md:** a short "how to read this folder" overview (what each phase decided; four "the AI was wrong and we caught it" examples linking to rows: case-insensitive JSON keys bypass (03), approval of an unread revision (05), shutdown stranding a message (06), counter contradicting the server (07)); the Phase 4 "live run still owed" is answered in the overview, rows are not rewritten; every row checked for "proposed / verified, changed or rejected"; placeholder rows for `00b` (planning/merge session, owner adds the file) and `08-phase-8-delivery.md`. Existing exports are not edited; scrub clean.

### Task 7: Recording and screenshots
- [ ] Re-record `docs/screenshots/demo.mp4` with the current UI (Chrome DevTools screencast, mock mode, small window); target under 1 MB; the SMS counter shows the current value. Retake any screenshot a fix changed. If it cannot be made small and current, remove it and its README link.

### Task 8: Rehearsal 2 (certification)
- [ ] Repeat Task 1 from a fresh clone of the final **code** commit, plus every README command. Expected: all green, timings recorded.
- [ ] README note: `Verified from a clean clone on <date> at commit <last code commit>; only documentation changed after it. With: <versions>. Docker base images <were / were not> already cached.`

### Task 9: Evaluator review
- [ ] Fresh reviewer on the most capable model (owner asked for it): reads README and the rehearsal log as an evaluator: could I run it in five minutes, did I understand the decisions, where did I get stuck, which claim is unproven. Gets a clean clone path, not this conversation.
- [ ] Fix Critical/Important findings (code fixes RED first), ledger the rest. Re-run the affected checks; if code changed, repeat Task 8.

### Task 10: Delivery report
- [ ] Table: each CASE.md deliverable and scored requirement -> file -> evidence (command and result).
- [ ] `ai-sessions/README.md` row for Phase 8 final text. Delete the workspace once clean. No merge, no push: the owner decides. Reminders for the owner: export `08-phase-8-delivery.md`, add the `00b` planning export, LICENSE, remote and push.
