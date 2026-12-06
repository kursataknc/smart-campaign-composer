# Phase 14: Browser End-to-End Tests Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (the owner chose inline execution). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A small Playwright suite that drives the real UI in Chromium against the real compose stack (real Postgres, real nginx, real dispatcher, mock provider, mock LLM), behind its own `make e2e-browser` target and its own CI job.

**Architecture:** `e2e/` is a separate npm package (own lockfile, never in the frontend image or vitest). `scripts/e2e-browser.sh` starts a **separate compose project** (`composer-e2e`: own containers, volume, database `composer_e2e`, own host ports) with `LLM_MODE=mock` and zero mock faults, runs Playwright, and tears the project down with its volume. Tests create their own campaigns, one worker, no shared state; a global setup empties the campaign tables of the e2e database only.

**Tech Stack:** `@playwright/test` pinned exactly (1.65.2 at plan time), Chromium only, `@axe-core/playwright` (decision D4), Node 24 in CI, existing Docker Compose, POSIX sh, GNU Make 3.81.

**Spec:** the Phase 14 brief from the owner (this session), `docs/adr/0008-frontend-proxy-and-flow.md` (D11 is reversed), ADR-0006, ADR-0011, ADR-0012.

## Global Constraints

- Conversation Turkish; code, comments, commits, README, DECISIONS in English.
- No real model, no API key, no network at test time: the e2e stack passes `LLM_MODE=mock` and `ANTHROPIC_API_KEY=` explicitly, so a key in the owner's `.env` can never reach it. (The only network use is the one-time Chromium download.)
- `make test`, `make e2e`, `make test-proxy` and the four existing CI jobs are not changed. No browser download in them.
- Makefile stays GNU Make 3.81 compatible. Host ports come from the environment or `.env` through `scripts/env-get.sh`, never hardcoded in compose, Make or scripts.
- No fixed sleeps: web-first assertions and condition waits only. `retries: 0` everywhere; a flaky test is fixed, not retried.
- Chromium only; version locked by `e2e/package-lock.json`; browser cache in CI.
- The owner's dev stack (default ports, project `insiderone`, volume with their campaigns) is never touched: no `make down`, no truncation, no port reuse.
- Failure artifacts (trace, screenshot) may only contain fake seed data; the CI job runs without secrets and a guard step scans the artifact directory before upload.
- Commits: atomic Conventional Commits (`test`, `ci`, `docs`, `chore`; scopes `web`, `ci`, `docs`, plus `llm` for D1), build never broken, `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. No push, no merge.
- TDD equivalent: each flow is shown red against a deliberately broken app (mutation list below) before its commit.

## Decisions for the owner (the plan assumes the recommended option)

- **D1 Unsupported-brief screen.** The mock LLM ignores the brief, so this screen is unreachable. Recommended: `demoModel` answers `{"unsupported":{"reason":"..."}}` when the brief mentions viewing a product (`viewed`, `görüntüle`), the example ADR-0009 and the README already name as inexpressible; Go test first; README's "it ignores the brief" sentence is updated. Rejected alternative: `page.route` returning a canned 422 (no server in the loop, which is what the component tests already do). **This touches `backend/internal/llm/demo.go`: a deviation from "tests only", so I need your yes.**
- **D2 Failed and "possibly delivered" messages are forged in the e2e database after a real run.** The system is built so an ambiguous send is replayed, not failed (the mock remembers the key), so no mock fault rate produces one on demand. The test runs a real campaign to `completed`, then marks a few of its messages `failed` with attempt rows (`transient`, `timeout_ambiguous`) by SQL inside the e2e project only. Everything after that is real: the failed view, the gate, the server's round and confirmation checks, the resend, the dispatcher and the completion sweep. Natural failures remain covered by `make e2e` with fault env and the Go tests. Rejected: restarting the mock with `MOCK_SERVER_ERROR_RATE=1` per group (slow, still cannot make ambiguity).
- **D3 Separate stack, ports and directory.** `composer-e2e` project, ports `E2E_FRONTEND_PORT=18081`, `E2E_SERVER_PORT=18080`, `E2E_POSTGRES_PORT=15432`, `E2E_MOCK_PORT=19090` (env, `.env` or these defaults; added to `.env.example`), because your dev stack is running on the default ports with your data. The package lives in root `e2e/`, not `frontend/e2e/`: the frontend image's `COPY . .` and `.dockerignore` (root-only `node_modules`) would otherwise pull it into the build context.
- **D4 axe-core in the real browser (addition).** ADR-0008 D8 says colour-contrast and landmark rules cannot run in jsdom, so contrast was "a manual look". `@axe-core/playwright` on the screens each flow visits (light and dark) closes that and doubles as the Phase 11-13 accessibility report. Fails only on `serious`/`critical`; the rest is reported. Drop it if you want the suite smaller.

## Fake clock and waiting (the owner asked for a reasoned choice)

- **No fake clock in the server.** `clock.Real` stays; a time override in the production binary would be a test backdoor next to the send path. Rejected: an `E2E_CLOCK_OFFSET` env.
- **Nothing waits for a send time.** The browser flow picks `now + 1 day` (far from the 60 s past and 30 day edges), asserts the scheduled panel, and cancels. "A campaign really goes out at its time" is already proven with the real clock by `make e2e` (25 s, condition polling) and with the fake clock by `TestScheduled_*`; repeating it in a browser would cost a minute for no new browser-level fact.
- **Zones are deterministic through Playwright context options** (`timezoneId`, `locale`, `colorScheme`), not by faking `Date`. The suite runs the same wall-clock pick in `Europe/Istanbul` and `America/New_York` (no DST transition within 30 days of 2026-12-06 in either) and asserts the instant in the request body.
- **Everything else waits on conditions:** `expect(locator).toHaveText/toBeVisible` with a 20 s expect timeout, a 90 s test timeout, `expect.poll` for database state. Completion of a 540-message send is awaited on `[data-test="status"]` = Completed.

## Isolation

Per run: fresh project (`up -d --build --wait`, `down -v` at the end unless `E2E_KEEP=1`), seed of 5000 fake users, mock faults all `0` (so `sent == total` is exact). Per suite: `global-setup.ts` asserts `current_database() = 'composer_e2e'` and truncates `campaigns, campaign_contents, messages, message_attempts, llm_calls` (CASCADE; `users` stay). Per test: the test creates its campaign (UI or API) and only asserts on it, found by id or by a unique brief marker `[e2e <test id>]`. `workers: 1`, `fullyParallel: false`. The helper refuses to run SQL unless the compose project name is `composer-e2e`.

## Flows

1. **Happy path.** Brief (example) → create → audience numbers → Generate → final content → Approve (double-click) → live panel until Completed; `sent == total`, `failed == 0`; reload restores the completed panel; campaign shows in `/campaigns`.
2. **Unsupported brief, and dead ends.** "…viewed a product…" → alert with the model's reason; still on the brief; `/c/<random uuid>` shows not found.
3. **Scheduling.** Past time keeps Approve closed with the reason; same pick in two zones sends different `send_at` and shows zone, offset, UTC; approve → "Scheduled for…" panel, nothing sent; Cancel → "Keep" leaves it, "Yes" cancels; cancelled note; reload and list agree; no Cancel button after cancel.
4. **List, failed messages, resend.** Completed campaign with forged failures: reasons shown, no contact data; with an ambiguous row Resend is disabled until the box is ticked; resend completes, failed gone, round 2 of 3; a second tab with the old round gets the stale-round message and re-reads.
5. **SMS field.** Segment estimate for the demo SMS ("2 messages", the Turkish letters); name-budget warning ("may not fit the longest name") appears for a text that fits at 10 characters but not at the revision's `max_first_name_runes` (read from the API, not assumed); Save closes only past the limit at 10.

## Review Focus

- Double-click on Approve queues one set of messages (flow 1: `queued.total` equals the audience, `sent == total`).
- Reload after or during sending restores the panel from `/c/:id` (flow 1).
- A campaign id that does not exist ends on a "not found" card, not a blank page (flow 2).
- The same local time picked in two zones sends two different instants and says so (flow 3).
- A second tab holding an old resend round is refused and re-reads instead of resending (flow 4).

## Mutation list (each must turn its flow red; recorded in the final report)

| Flow | Temporary break | Expected red |
|---|---|---|
| 1 | `ApproveBar.vue`: `:disabled="true"` | the Approve click times out |
| 1 | `stores/live.ts`: ignore a `completed` snapshot | status never reaches Completed |
| 2 | `demo.go`: delete the unsupported branch | no alert with a reason |
| 2 | `BriefStep.vue`: remove the `reason` paragraph | reason text missing |
| 3 | `ApproveBar.vue`: send `sendAt: null` | scheduled panel never appears |
| 3 | `LivePanel.vue`: `confirmCancel` does nothing | cancelled note never appears |
| 4 | `FailedMessages.vue`: `blocked` ignores `ambiguous` | Resend enabled before the box is ticked |
| 4 | `FailedMessages.vue`: drop the `reread` watcher | stale-tab list not re-read |
| 5 | `Counter.vue`: remove the `warn` branch | no "may not fit" |
| 5 | `ContentStep.vue`: remove `SmsSegments` | no estimate |

## File Structure

- `e2e/package.json`, `package-lock.json`, `tsconfig.json`, `playwright.config.ts` (chromium, `testIdAttribute: 'data-test'`, `workers: 1`, `retries: 0`, `trace/screenshot` on failure, reporter `list` + `html`).
- `e2e/support/stack.ts` (base URL, project name, `sql(statement)` through `docker compose -p composer-e2e exec -T postgres psql`), `api.ts` (create, stream, edit, approve, wait-completed over `request`), `failures.ts` (`forgeFailures(campaignId, {transient, ambiguous})`), `a11y.ts` (axe helper), `global-setup.ts`.
- `e2e/tests/{happy-path,unsupported,scheduling,failed-resend,sms-field}.spec.ts`.
- `scripts/e2e-browser.sh` (lifecycle, ports, repeat), `scripts/e2e-artifacts-guard.sh` (CI scan).
- `Makefile` (`e2e-browser`, `help` line, `.PHONY`), `.github/workflows/ci.yml` (job `browser-e2e`), `.env.example`, `.gitignore` (`e2e/node_modules`, `e2e/test-results`, `e2e/playwright-report`), `CLAUDE.md` (commands, layout).
- `backend/internal/llm/demo.go` + `demo_test.go` (D1).

## Tasks

### Task 1: Package, config, one smoke test

**Files:** Create `e2e/package.json`, `e2e/package-lock.json`, `e2e/tsconfig.json`, `e2e/playwright.config.ts`, `e2e/tests/smoke.spec.ts`; Modify `.gitignore`.
**Interfaces:** Produces the `playwright.config.ts` contract all later tasks use: `baseURL` from `E2E_BASE_URL`, `testIdAttribute: 'data-test'`, `globalSetup: './support/global-setup.ts'` (added in Task 3).

- [ ] Step 1: `npm install -D --save-exact @playwright/test@1.65.2 @axe-core/playwright typescript` in `e2e/`; `engines.node` copied from the frontend.
- [ ] Step 2: write `smoke.spec.ts`: `test('the brief step is the home page')` expects heading "Describe the campaign" and the "Use the example brief" button. Run `npx playwright install chromium` (one-time download, reported with size) and the test against the owner's running dev stack read-only (`E2E_BASE_URL=http://127.0.0.1:8081`, GET only; nothing is created). Expected: PASS.
- [ ] Step 3: commit `chore(web): add the Playwright package for browser end-to-end tests`.

### Task 2: Stack lifecycle script and make target

**Files:** Create `scripts/e2e-browser.sh`; Modify `Makefile`, `.env.example`, `CLAUDE.md`.
**Interfaces:** Produces `make e2e-browser` (env: `E2E_REPEAT=N`, `E2E_KEEP=1`, `E2E_GREP=<pattern>`), exports `E2E_BASE_URL`, `E2E_PROJECT=composer-e2e`, `E2E_DB=composer_e2e` to the tests.

- [ ] Step 1: red check: run the script with `E2E_PROJECT=insiderone` and expect it to refuse with exit 2 and touch nothing (the safety rule).
- [ ] Step 2: implement the script (`set -eu`; ports via `env-get.sh E2E_* default`; `COMPOSE_PROJECT_NAME` and port/db/mock-rate/LLM variables passed in the environment of every `docker compose` call; `up -d --build --wait`; `trap` tears down with `down -v` unless `E2E_KEEP=1`; `E2E_REPEAT` loops the whole suite and prints `N/N passed`). Target in the Makefile is one line, 3.81 safe.
- [ ] Step 3: run `make e2e-browser` with only the smoke test: stack up, test passes, project gone afterwards (`docker ps` and `docker volume ls` show nothing named `composer-e2e`), dev stack untouched (same container ids before and after).
- [ ] Step 4: `make test-scripts` still green (new `.env.example` keys must not trip `test-config.sh`). Commit `chore(web): add make e2e-browser with its own compose project`.

### Task 3: Support helpers and global setup

**Files:** Create `e2e/support/{stack,api,failures,a11y,global-setup}.ts`.
**Interfaces:**
- `sql(statement: string): Promise<string>`: refuses unless `E2E_PROJECT === 'composer-e2e'` and `select current_database()` is `composer_e2e`.
- `createCampaign(request, brief): Promise<{id: string}>`, `streamContent(request, id): Promise<{revision: number; maxFirstNameRunes: number}>`, `approve(request, id, revision, sendAt?)`, `waitCompleted(request, id): Promise<void>` (`expect.poll` on `GET /api/campaigns/{id}`).
- `forgeFailures(id: string, n: {transient: number; ambiguous: number}): Promise<void>`: marks that many `sent` rows `failed` and inserts the matching `message_attempts` rows (outcomes `transient` with HTTP 503, `timeout_ambiguous`).
- `expectNoSeriousA11yViolations(page, label): Promise<void>`: axe, `serious` and `critical` fail, the rest `console.log`ged for the report.

- [ ] Step 1: red: run a throwaway spec calling `sql('select 1')` with `E2E_PROJECT` unset and with a wrong database; expect the refusal error both times.
- [ ] Step 2: implement; global setup truncates the five tables. Verify `forgeFailures` against the real failed endpoint once Task 7 has a campaign (its test is Task 7's red-green).
- [ ] Step 3: commit `test(web): add stack, api, failure-forging and a11y helpers for browser tests`.

### Task 4: Flow 1, happy path

**Files:** Create `e2e/tests/happy-path.spec.ts`.
- [ ] Step 1: write `test('brief to a completed delivery')` and `test('a double click on Approve queues once, and a reload keeps the result')`: assertions on audience (`total`, `sms`, `email` visible, numbers > 0), content revision 1 "written by the AI", Approve, `status` = "Completed", `failed == 0`, `sent == total` from the `sms-sent`/`email-sent`/`progress-text` cells, `/campaigns` row with the brief marker; axe on the audience, review and live screens in light and dark.
- [ ] Step 2: run green. Apply both mutations, see red with the failing assertion named, restore with `git checkout -- frontend`, run green again.
- [ ] Step 3: commit `test(web): browser flow from brief to completed delivery`.

### Task 5: Flow 2, unsupported brief (needs D1)

**Files:** Modify `backend/internal/llm/demo.go`, `demo_test.go`; Create `e2e/tests/unsupported.spec.ts`.
- [ ] Step 1: Go test first: `TestDemoModel_ViewedProductBriefIsUnsupported` (a brief with "viewed" in the user text gets a tool input that `parseUnsupported` accepts with a reason of at most `MaxReasonRunes`), `TestDemoModel_OtherBriefsKeepTheSampleSegment`. Run `go test ./internal/llm -run DemoModel -count=1`: FAIL. Implement `demoModel.Call` branch; PASS; whole `internal/llm` package green.
- [ ] Step 2: Playwright: `test('a brief the rule language cannot express shows the model's reason')` and `test('an unknown campaign id ends on not found')`. Mutations 2a and 2b (see table); rebuild the e2e image for the backend one (`make e2e-browser` rebuilds).
- [ ] Step 3: commit `test(llm): the demo model declines a brief about viewed products` then `test(web): browser flow for an unsupported brief and a missing campaign`; README sentence about the demo model changes in Task 10.

### Task 6: Flow 3, scheduling

**Files:** Create `e2e/tests/scheduling.spec.ts`.
- [ ] Step 1: three tests with their own context options: `scheduling in Istanbul and New York sends different instants` (`test.use({timezoneId})` per describe; asserts the `send_at` of the intercepted `POST /approve` request body equals the expected UTC and the zone note shows name, offset and UTC), `a past time keeps Approve closed and says why`, `a scheduled campaign can be kept, then cancelled` (panel, Keep, Yes, cancelled note, no Cancel button, reload, list row says Cancelled). Helper picks the time with `fill('YYYY-MM-DDTHH:mm')` computed from the real now + 1 day in the context zone.
- [ ] Step 2: green; mutations 3a, 3b red; restore; green.
- [ ] Step 3: commit `test(web): browser flow for scheduled sending and cancel`.

### Task 7: Flow 4, list, failed messages, resend

**Files:** Create `e2e/tests/failed-resend.spec.ts`.
- [ ] Step 1: `test('failed messages are readable without contact data and resend only after confirming')` (helpers: real campaign to completed, `forgeFailures(id, {transient: 2, ambiguous: 1})`, reload; asserts table rows 3, reason texts, no `@` or digits-only phone in the page text, Resend disabled, tick, enabled, click, status returns to Completed, failed note gone, "Resend round 2 of 3" is not shown because nothing failed any more) and `test('a stale tab is refused and re-reads')` (two pages, same campaign, A resends, B ticks and resends: error alert, list re-read, no second resend: sent count unchanged).
- [ ] Step 2: green; mutations 4a, 4b red; restore; green. Record how many `make e2e` SKIPPED lines this covers.
- [ ] Step 3: commit `test(web): browser flow for failed messages, the confirmation gate and a stale tab`.

### Task 8: Flow 5, SMS field

**Files:** Create `e2e/tests/sms-field.spec.ts`.
- [ ] Step 1: `test('the SMS estimate and the name budget warn before the server does')`: API-prepared draft with content, open `/c/:id`, assert `sms-segments` text for the demo SMS, then fill texts built from the real `maxFirstNameRunes`: length `160 - maxFirstNameRunes + 10 + k` style cases (fits at 10 only: "may not fit the longest name", Save enabled; over at 10: "over the limit", Save disabled and `aria-invalid`); a text containing `{{city}}` shows the variable warning.
- [ ] Step 2: green; mutations 5a, 5b red; restore; green.
- [ ] Step 3: commit `test(web): browser flow for the SMS estimate and the name budget`.

### Task 9: CI job and artifact guard

**Files:** Modify `.github/workflows/ci.yml`; Create `scripts/e2e-artifacts-guard.sh`.
- [ ] Step 1: red: run the guard on a directory with a planted `sk-ant-...` string and a planted `Authorization: Bearer` header; expect exit 1 for both, exit 0 on a clean directory.
- [ ] Step 2: job `browser-e2e` (own job, `ubuntu-latest`, `permissions: contents: read`): checkout, `setup-node` 24 with npm cache on `e2e/package-lock.json`, `actions/cache` for `~/.cache/ms-playwright` keyed on the lockfile hash, `npm ci` in `e2e`, `npx playwright install --with-deps chromium` (cache hit: `install-deps chromium`), `cp .env.example .env`, `make e2e-browser`; on failure: guard, then `actions/upload-artifact` of `e2e/test-results` and `e2e/playwright-report` (7 days), compose logs tail. Validate the YAML (`python3 -c 'yaml.safe_load'`; `actionlint` if installed).
- [ ] Step 3: commit `ci: add a browser end-to-end job with a Chromium cache and an artifact guard`.

### Task 10: Stability, documentation, findings

- [ ] Step 1: `E2E_REPEAT=10 make e2e-browser`; paste the per-run result; any failure gets a root cause, a fix and a new 10 runs (retry never added). Also run once with the machine busy (`E2E_REPEAT=3` while a `go test -race` runs) as a cheap load check. Record total time per run.
- [ ] Step 2: docs, one commit each: `docs(docs): ADR-0008 update reversing D11` (reason, what stays out of scope: no visual regression, one browser, no real-model flow, no clock-driven send, failures forged), DECISIONS.md line (alternatives: keep D11; `page.route` mocks; forged vs fault-injected; real server clock offset), README (Tests table row, CI paragraph, layout row `e2e/`, remove item 4 from "With more time", mock-model sentence for D1), `CLAUDE.md` commands and layout, `ai-sessions/README.md` row for `14-phase-14-browser-e2e.md`. `make scrub-sessions` clean.
- [ ] Step 3: write the browser findings (visual, wording, accessibility from the axe output and screenshots saved under the scratchpad, **not** `docs/screenshots`) into the final report.

### Task 11: Review and close

- [ ] Step 1: fresh reviewer on the most capable model over `main..HEAD` (Fable 5.2 subagent) with the Global Constraints and mutation table as its brief. Critical/Important: a failing test first, then the fix; minors deferred in the report.
- [ ] Step 2: `make test` exit 0, `make e2e-browser` green, `make test-proxy` and `make e2e` green on the dev stack (read-only against it), `make scrub-sessions` clean. Final report: commit list, outputs, the 10 runs, CI timing, reviewer findings, deferred minors, honest notes.

## CI cost and time (estimate, not measured: there is no runner here)

New job runs in parallel with the others. Cold: compose build ~2-3 min, Chromium download and OS deps ~1-1.5 min, suite ~1.5-2.5 min (flow 1 sends about 540 messages at 100/s per channel, a few seconds): about 5-7 min. Warm Chromium cache: about 4-5 min. Real numbers come from the first run on a runner; local timings go in the report.

## Risks

- **Chromium may not run inside the tool sandbox** (download path, sandboxing). Mitigation: first thing in Task 1; if blocked I stop and tell you what to run with `!`.
- **Port clashes** for `18080/18081/15432/19090`: env-overridable; the script checks they are free and says which one is not.
- **The dev stack and the e2e stack run Docker at the same time** (memory, build time on this Mac). Accepted.
- **Forged failures (D2)** can drift from the schema: `forgeFailures` is checked through the real failed endpoint in its own test, so a migration that changes `message_attempts` fails loudly.
- **`data-test` hooks, not roles:** the suite leans on the existing `data-test` attributes; where a role locator reads better it is used (also a free accessibility check).
- **Trace size and content:** traces hold network bodies; they hold fake data only, and the guard step blocks upload on key or header patterns.

## Self-review

Spec coverage: workspace/branch (no switch), reversed D11 and its record (Task 10), five flows (Tasks 4-8), mock LLM only (Global Constraints, D1), separate make target and CI job (Tasks 2, 9), no sleeps and clock choice (section above), 10-run proof (Task 10), failure artifacts and secrets (Task 9), pinned toolchain outside the image (Tasks 1, D3), mutation proof (table), isolation (section above), existing checks unchanged (Global Constraints), review, ADR/DECISIONS/README/ai-sessions (Tasks 10, 11), findings report without touching `docs/screenshots` (Task 10, step 3). Names: `forgeFailures`, `sql`, `E2E_PROJECT`, `E2E_DB`, `E2E_BASE_URL` are the same in every task. Open: D1 to D4 need an answer before Task 1.
