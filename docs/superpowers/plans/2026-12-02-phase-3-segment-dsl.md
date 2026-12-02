# Phase 3: Segment DSL, Validator and SQL Compiler Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `internal/segment` turns an untrusted JSON segment rule into a validated tree and then into one parameterized SQL query that always carries the channel consent filter; `internal/clock` supplies `now`; a JSON Schema of the DSL is available for the Phase 4 tool definition.

**Architecture:** `Parse` (size, token depth, unknown keys) -> `Validate` (allowlist tables for fields, operators, relations, types, limits) -> `Compile` (pure: tree + channel + clock -> `Compiled{SQL, Args}`). Compile validates again, so SQL is never produced from an unvalidated tree. Identifiers come only from one fixed table in Go; every value, including time cutoffs and the channel, is a `$n` argument. The consent `EXISTS` is added by the compiler as a top-level `AND` around the whole tree, so an `or` or `not` written by the LLM cannot bypass it.

**Tech Stack:** Go 1.27 stdlib plus existing `pgx/v5`; no new dependencies. Tests run against the throwaway real Postgres (`make test-backend`), never mocked.

**Spec:** `docs/superpowers/specs/2026-12-02-smart-campaign-composer-design.md` ("Segment DSL", "Request flow" step 2, "Testing"). Rules: `CLAUDE.md` (hard rules 1, 2, 3). Earlier decisions: ADR-0001, ADR-0002, ADR-0003. Real schema: `backend/migrations/0001_init.sql`.

## Global Constraints
- English code, comments, commits. Conventional Commits; there is no `clock` scope, so clock work uses `segment` (its only consumer now). Each message ends with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`, is passed with `git commit -F <scratchpad file>` (never `-F -`), stages explicit paths (no `git add -A`), and no push.
- Before every commit: relevant tests with `-count=1` (a `(cached)` line is not evidence) and `make scrub-sessions`.
- Hard rule 1: LLM text never reaches SQL as text. Only fixed identifiers from the allowlist table are concatenated; all values are `$n` args.
- Hard rule 2: `clock.Clock` has a real and a fake implementation; no test reads the wall clock for `now`.
- Hard rule 3: SQL behavior is proven on real Postgres.
- DSL limits (constants in `segment/limits.go`): input <= 16 KiB, depth <= 6, nodes <= 40, `within_days` 1..365, string value <= 64 runes, `in` list 1..20 values, `where` entries per relation <= 5, numbers finite and `|x| <= 1e9`.
- Window semantics (to be recorded in ADR-0004): `within_days = N` means `occurred_at >= now - N*24h AND occurred_at <= now`, inclusive at both ends, fixed 24h days (UTC), future events excluded.
- `city`/`language` compare exactly (case and diacritics as stored). The seed stores `Istanbul`; matching `İstanbul` is Phase 4's job (prompt and schema must carry the allowed values).
- Simplification (documented in design doc): "added to cart but did not buy in 30 days" = `exists(cart_events, event_type=added, within 30d) AND not_exists(orders, within 30d)`. It does not model "cart event followed by no order after it".
- No LLM code in this phase; only the schema function.

## DSL shape (decided here, pinned by tests)
```json
{"and": [
  {"field": "city", "op": "eq", "value": "Istanbul"},
  {"exists": {"relation": "cart_events", "within_days": 30,
              "where": [{"field": "event_type", "op": "eq", "value": "added"}]}},
  {"not_exists": {"relation": "orders", "within_days": 30}}
]}
```
A node has exactly one kind: `and` / `or` (non-empty arrays of nodes), `not` (one node), a field condition (`field`, `op`, `value`), `exists`, or `not_exists` (a relation block). Allowlist table: `users`: `city`, `language` (string; `eq`, `neq`, `in`). `cart_events`: `event_type` (enum `added|removed`; `eq`, `neq`), `category` (string; `eq`, `in`). `orders`: `total` (number; `gt`, `gte`, `lt`, `lte`). `where` entries are field conditions only, taken from the relation's own allowlist.

## Review Focus
1. **Injection through values and identifiers:** `'`, `; DROP TABLE users`, `UNION SELECT`, `--`, `/* */`, NUL byte, unicode lookalikes in values are bound as args and leave `users` intact (executed on real Postgres); the same text in `field`, `op` or `relation` is a validation error, never SQL (Tasks 3, 4, 5).
2. **Consent bypass:** revoked users never appear for either channel, including under `or`, `not`, `neq`, and a rule that matches everyone; an unknown or empty channel fails instead of dropping the filter (Tasks 4, 5).
3. **Depth/size DoS:** a 16 KiB `{"not":{"not":...` chain, 100 000 nested brackets, a 10 MB body and 10 000-wide `and` are rejected cheaply before struct decode or SQL generation (Task 2).
4. **Time boundary:** an event exactly at `now - N days` is in, one second older is out, one second after `now` is out; `within_days` of 0, -1, 366 and 9223372036854775807 are rejected; the fake clock moves the window (Tasks 1, 5).
5. **Parse looseness:** unknown keys, two kinds in one node (`{"and":[...],"not":{...}}`), empty `and`, `"value": null`, wrong value type (`in` with a string, `eq` with a list, `total` as string), trailing JSON after the document, duplicate keys, and `1e999` numbers are errors (Tasks 2, 3).

---

### Task 1: `clock` package and the ADR-0003 correction

**Files:**
- Create: `backend/internal/clock/clock.go`, `backend/internal/clock/clock_test.go`
- Modify: `docs/adr/0003-mock-provider-and-idempotency.md` (the "A `clock` package now" rejected-alternative bullet and the "No lock is held across `Sleep`" bullet, which say the clock arrives in Phase 6)

**Interfaces:**
- Produces: `type Clock interface{ Now() time.Time }`; `type Real struct{}` (`Now` returns `time.Now().UTC()`); `type Fake struct` with `func NewFake(t time.Time) *Fake`, `(*Fake).Now() time.Time`, `(*Fake).Set(t time.Time)`, `(*Fake).Advance(d time.Duration)`, safe for concurrent use. `Now` always returns UTC.

- [ ] **Step 1: Write failing tests** `TestFake_returnsSetTimeInUTC` (constructed with a `+03:00` time, `Now().Location() == time.UTC` and same instant), `TestFake_advanceAndSet`, `TestFake_concurrentUse` (run with `-race`), `TestReal_isCloseToWallClock` (within 5 s; the only test allowed to read the wall clock), `TestInterfaceSatisfied` (compile-time `var _ Clock = ...` for both).
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/clock/ 2>&1 | tail -20`. Expected: FAIL (does not compile).
- [ ] **Step 3: Implement** `Clock`, `Real`, `Fake` (one mutex).
- [ ] **Step 4: Run** `cd backend && go test -race -count=1 ./internal/clock/ 2>&1 | tail -20`. Expected: `ok`.
- [ ] **Step 5: Fix ADR-0003**: replace "a `clock` package arrives in Phase 6" with "the `clock` package arrived in Phase 3 (ADR-0004); the mock still takes an injected `Sleep` because it needs to wait, not to read the time", and reword the rejected-alternative bullet to say it was deferred when written and is now present. Do not touch other lines.
- [ ] **Step 6: Commit** `feat(segment): add Clock interface with real and fake implementations` (stage the four paths explicitly; body: within_days needs an injectable now, ADR-0003 corrected because the clock came earlier than planned).

### Task 2: DSL types and `Parse`

**Files:**
- Create: `backend/internal/segment/dsl.go`, `backend/internal/segment/limits.go`, `backend/internal/segment/parse.go`, `backend/internal/segment/parse_test.go`

**Interfaces:**
- Produces:
  - `type Cond struct{ Field, Op string; Value any }` (json `field`, `op`, `value`).
  - `type Relation struct{ Relation string; WithinDays int; Where []Cond }` (json `relation`, `within_days`, `where`).
  - `type Node struct{ And, Or []Node; Not *Node; Cond; Exists, NotExists *Relation }` (`Cond` embedded; every key `omitempty`; `And`/`Or` are `[]Node` so an empty array is distinguishable from absent by `!= nil`).
  - Limits constants `MaxInputBytes`, `MaxDepth`, `MaxNodes`, `MaxWithinDays`, `MaxStringRunes`, `MaxInValues`, `MaxWhere`, `MaxNumber` with the values in Global Constraints.
  - `func Parse(data []byte) (Node, error)`: (1) rejects `len(data) > MaxInputBytes` before reading; (2) walks `json.Decoder.Token()` and rejects nesting deeper than `2*MaxDepth + 4` brackets before any struct decode; (3) decodes with `DisallowUnknownFields` and `UseNumber`-free float64 values; (4) rejects trailing data after the first value; (5) rejects duplicate keys in one object (detected in the token walk). Errors wrap `ErrInvalidSegment`; `errors.Is(err, ErrInvalidSegment)` holds for every failure in this package (Parse and Validate).

- [ ] **Step 1: Write failing tests** `TestParse_valid` (the sample DSL above round-trips to the expected `Node` value), `TestParse_rejects` (table, each `wantErr`): unknown key `{"and":[],"bogus":1}`, unknown key inside a relation, trailing `{} {}`, trailing garbage, duplicate key `{"field":"city","field":"language",...}`, empty input, non-object (`[]`, `"x"`, `null`, `1`), 16 KiB + 1 body, `{"not":` repeated to 16 KiB (token depth), 100 000 `[`, `1e999` value. `TestParse_hugeBodyRejectedBeforeDecode` (10 MB input returns in < 1 s and the error mentions the size limit). `TestParse_errorsAreInvalidSegment`.
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/segment/ 2>&1 | tail -20`. Expected: FAIL (does not compile).
- [ ] **Step 3: Implement** the types, constants and `Parse` as specified. Error text must not echo more than 40 runes of input (`%q`).
- [ ] **Step 4: Run** same command with `-race`. Expected: `ok`.
- [ ] **Step 5: Commit** `feat(segment): add segment DSL types and a size/depth/unknown-key limited parser`.

### Task 3: Allowlist and `Validate`

**Files:**
- Create: `backend/internal/segment/schema_table.go` (the single allowlist table), `backend/internal/segment/validate.go`, `backend/internal/segment/validate_test.go`

**Interfaces:**
- Consumes: Task 2 types and limits.
- Produces:
  - Unexported table: `type fieldSpec struct{ Column string; Type valueType; Ops []string; Enum []string }`, `type relationSpec struct{ Table, Alias, TimeColumn string; Fields map[string]fieldSpec }`, `var userFields map[string]fieldSpec`, `var relations map[string]relationSpec` (`orders` -> `orders`/`placed_at`, `cart_events` -> `cart_events`/`occurred_at`). This table is the only source of SQL identifiers and of the JSON Schema enums (Task 6).
  - `func Validate(n Node) error`: wraps `ErrInvalidSegment`, collects all errors with a path (`and[1].exists.where[0].op: ...`) via `errors.Join`, so Phase 4 can feed them back for repair. Enforces: exactly one kind per node; non-empty `and`/`or`; `field` exists for its context (users at top level, the relation's own fields inside `where`); `op` allowed for that field; value type per field (string, number finite and bounded, enum member, `in` list of 1..20 strings, no `null`, no nested objects); string <= 64 runes and no NUL; `within_days` 1..365; relation known; depth <= 6 and nodes <= 40 counted over the whole tree (each `where` entry is a node one level below its relation); `where` <= 5.

- [ ] **Step 1: Write failing tests** `TestValidate_accepts` (sample brief rule; `or`/`not` nesting; `in` lists; `orders.total gte 100`; `category in [...]`; max depth exactly 6; exactly 40 nodes), `TestValidate_rejects` (table with a named reason each: unknown field, operator not allowed for field (`city gt`), relation not in allowlist (`users`, `channel_consents`, `pg_user`), field from the wrong table (`total` at top level, `city` inside `where`), two kinds in one node, empty node `{}`, empty `and`, `null` value, type mismatches (`in` with a string, `eq` with a list, `total` as string, `event_type` outside enum), `within_days` 0, -1, 366, 1<<62 (float64 from JSON), string of 65 runes, NUL byte, depth 7, 41 nodes, 21 `in` values, 6 `where` entries, missing `within_days`), `TestValidate_collectsAllErrors` (a tree with three faults reports three paths), `TestValidate_errorEchoIsBounded` (a 10 000 rune field name is echoed in at most 40 runes).
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/segment/ 2>&1 | tail -20`. Expected: FAIL (`Validate` undefined).
- [ ] **Step 3: Implement** table and `Validate`. Counting depth and nodes is one recursive walk; stop descending past `MaxDepth` so the validator itself is bounded.
- [ ] **Step 4: Run** same command with `-race`. Expected: `ok`.
- [ ] **Step 5: Commit** `feat(segment): validate segment rules against a fixed allowlist`.

### Task 4: `Compile` (pure, golden SQL)

**Files:**
- Create: `backend/internal/segment/compile.go`, `backend/internal/segment/compile_test.go`

**Interfaces:**
- Consumes: `Validate`, the allowlist table, `clock.Clock`.
- Produces:
  - `type Channel string`; consts `ChannelSMS = "sms"`, `ChannelEmail = "email"`.
  - `type Compiled struct{ SQL string; Args []any }`.
  - `func Compile(n Node, ch Channel, clk clock.Clock) (Compiled, error)`: calls `Validate` first; rejects any channel other than the two constants (`ErrInvalidSegment`-independent error `ErrUnknownChannel`); calls `clk.Now()` exactly once. Output shape: `SELECT u.id FROM users u WHERE (<tree>) AND EXISTS (SELECT 1 FROM channel_consents c WHERE c.user_id = u.id AND c.channel = $1::channel AND c.status = 'granted'::consent_status) ORDER BY u.id`. `$1` is the channel; the consent clause wraps the whole tree at the top level. Relations compile to correlated `EXISTS (SELECT 1 FROM <table> r WHERE r.user_id = u.id AND r.<time> >= $a AND r.<time> <= $b AND ...)` (`NOT EXISTS` for `not_exists`), cutoff and now as `time.Time` args, enum casts `$n::cart_event_type`, numbers `$n::numeric`, `in` as `= ANY($n::text[])` with `[]string`. `neq` compiles to `<>`. Args are numbered in emission order with no gaps.

- [ ] **Step 1: Write failing tests**: `TestCompile_goldenSQL` (table: sample brief for sms, same for email, `or` + `not`, `in`, `orders.total gte`; compares full SQL string and `Args` including the two `time.Time` values from `clock.NewFake(2026-12-02 12:00 UTC)`), `TestCompile_consentWrapsWholeTree` (for `or`, `not`, and a match-everyone rule the consent `EXISTS` appears after the closing paren of the tree, once, at top level), `TestCompile_unknownChannel` (``, `push`, `SMS`, `sms'; --` all return `ErrUnknownChannel` and empty SQL), `TestCompile_invalidTreeProducesNoSQL` (an invalid node returns an error and `Compiled{}`), `TestCompile_noUserTextInSQL` (for every injection-corpus rule that validates, after removing `$n` and `::type` tokens, the SQL contains exactly two single-quote characters (the fixed `'granted'` literal), no digits other than inside `$n` and fixed text, none of the corpus strings, and `$1..$len(Args)` are each used and contiguous), `TestCompile_callsClockOnce` (counting fake clock), `TestCompile_deterministic` (same input twice, same output).
  The corpus lives in `backend/internal/segment/corpus_test.go` (created in this task, reused in Task 5): a `[]struct{Name, JSON string; WantValid bool}` with `'`, `' OR '1'='1`, `'; DROP TABLE users; --`, `" UNION SELECT * FROM users --`, `/* */`, `\u0000`, `Istanbul‮`, fullwidth quotes `＇`, very long strings, 1e308 and `9223372036854775807` numbers, deep tree, unknown field/op/relation spelled as SQL, `within_days` 0/-1/huge.
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/segment/ 2>&1 | tail -20`. Expected: FAIL (`Compile` undefined).
- [ ] **Step 3: Implement** `Compile` with a small builder that appends args and returns the next `$n`; identifiers are read from the table only.
- [ ] **Step 4: Run** same command with `-race`. Expected: `ok`.
- [ ] **Step 5: Commit** `feat(segment): compile validated rules to parameterized SQL with consent always applied`.

### Task 5: Real-Postgres oracle, consent, time and injection tests

**Files:**
- Create: `backend/internal/segment/compile_pg_test.go`

**Interfaces:**
- Consumes: `testdb.New(t)`, `store.SeedAll`, `seeddata.Generate`, `Compile`, `clock.NewFake`, the Task 4 corpus.
- Produces: no new API. Helper `runIDs(t, pool, Compiled) map[int64]struct{}` inside the test file.

- [ ] **Step 1: Write the tests** (write them before the wiring is trusted: first run them with `Compile` temporarily returning an empty `Compiled{}` and show them RED, restore, then GREEN; the mutations in Task 7 are the second RED proof):
  - `TestOracle_sampleBrief`: `seeddata.Generate(Config{Users: 5000, Seed: 42, Now: 2026-12-02 12:00 UTC})`, `store.SeedAll`, fake clock at the same instant. Expected set computed in Go from the dataset only (city `Istanbul`, an `added` cart event with `OccurredAt` in `[now-30d, now]`, no order with `PlacedAt` in that window, consent for the channel `granted`), never from SQL. Assert set equality of user IDs (report the first 5 missing/extra IDs on failure) and `len >= 50`, for `sms` and for `email`.
  - `TestOracle_orNotNeq`: a second rule (`not(city Istanbul) AND (language en OR city Ankara)` and `category in [...]` with `orders.total gte`) checked against an independent Go oracle the same way.
  - `TestRevokedNeverSelected`: for each channel, rules `or(language tr, language en)` (everyone), `not(city Nowhere)`, and `neq` forms; assert no result ID has revoked consent for that channel, and that the dataset has at least 100 revoked users per channel so the test is not vacuous. Also a user with revoked sms and granted email is in the email result and absent from the sms result.
  - `TestTimeBoundary`: insert rows by hand around a fixed now with a fake clock: an `added` event at exactly `now-30d` (in), at `now-30d-1s` (out), at `now+1s` (out), at `now` (in); same for an order blocking a user. Then `Advance(24h)` and the earliest event leaves the window.
  - `TestInjectionCorpusOnRealDB`: for every corpus entry: `WantValid=false` must fail `Parse` or `Validate`; `WantValid=true` must compile, execute without a SQL error, return the expected (empty) set, and afterwards `count(*) FROM users` and `to_regclass('users')` are unchanged.
- [ ] **Step 2: Run** `make test-backend 2>&1 | tail -30`. Expected: `ok` for `internal/segment` (first run against the stub or a failing assertion must be seen RED at least once, shown in the output of the stub run).
- [ ] **Step 3: Run with proof of no cache and race** `cd backend && TEST_DATABASE_URL='postgres://composer:composer@127.0.0.1:5433/postgres?sslmode=disable' go test -race -count=1 ./internal/segment/ 2>&1 | tail -20`. Expected: `ok`.
- [ ] **Step 4: Commit** `test(segment): prove compiled rules against real Postgres with an independent oracle`.

### Task 6: JSON Schema for the Phase 4 tool

**Files:**
- Create: `backend/internal/segment/jsonschema.go`, `backend/internal/segment/jsonschema_test.go`

**Interfaces:**
- Produces: `func JSONSchema() map[string]any` (JSON Schema draft 2020-12 object, top-level `type: object`, recursive node via `$defs`/`$ref`, `additionalProperties: false` everywhere, `fields`, `ops`, enums and `relation` names generated from the Task 3 table, `within_days` `minimum 1 maximum 365`, string `maxLength 64`, `in` arrays `minItems 1 maxItems 20`). It cannot express depth/node limits or per-field operator pairing; `Validate` remains the authority (stated in the doc comment).

- [ ] **Step 1: Write failing tests**: `TestJSONSchema_marshals` (valid JSON, `type == "object"`), `TestJSONSchema_enumsComeFromTable` (field names, relation names, ops equal the table's sets, so adding a field to the table changes the schema), `TestJSONSchema_closedObjects` (every object schema has `additionalProperties == false`), `TestJSONSchema_acceptsSampleKeys` (every key used in the sample brief rule appears in the matching `properties`), `TestJSONSchema_deterministic` (marshals to identical bytes twice; maps are fine because `encoding/json` sorts keys).
- [ ] **Step 2: Run** `cd backend && go test -count=1 ./internal/segment/ 2>&1 | tail -20`. Expected: FAIL.
- [ ] **Step 3: Implement** `JSONSchema()` from the table.
- [ ] **Step 4: Run** same command. Expected: `ok`.
- [ ] **Step 5: Commit** `feat(segment): expose the segment DSL as a JSON Schema for the LLM tool`.

### Task 7: Mutation proof, docs, review

**Files:**
- Create: `docs/adr/0004-segment-dsl-and-compiler.md`
- Modify: `DECISIONS.md` (rows 5 and 6), `README.md` (status line, architecture bullets, "Not built yet"), `docs/superpowers/specs/2026-12-02-smart-campaign-composer-design.md` (Segment DSL section: one line on the documented simplification and the window semantics), `ai-sessions/README.md` (row for `03-phase-3-segment-dsl.md`; the export itself comes from the owner)

- [ ] **Step 1: Mutation runs** (each edit is temporary and reverted with `git checkout -- <file>`; show the failing test output, then the green run after revert, all with `-count=1`):
  1. delete the consent clause in `Compile` -> `TestRevokedNeverSelected`, `TestOracle_sampleBrief`, `TestCompile_consentWrapsWholeTree` fail;
  2. move the consent clause inside the tree (applied per `and` branch only) -> the `or`/`not` revoked cases fail;
  3. interpolate a string value with `fmt.Sprintf("'%s'", v)` -> `TestCompile_noUserTextInSQL` and the injection test fail;
  4. skip the operator allowlist check -> `TestValidate_rejects` fails;
  5. change `>=` to `>` on the lower bound, then drop the upper bound -> `TestTimeBoundary` fails both times;
  6. remove the token-depth walk in `Parse` -> the depth/size tests fail;
  7. remove `DisallowUnknownFields` -> the unknown-key cases fail;
  8. skip the `within_days >= 1` check -> the 0/-1 cases fail.
  Record each (mutation, test that went red) in the session notes for `ai-sessions/README.md`.
- [ ] **Step 2: Write ADR-0004** (context, decision, rejected alternatives, consequences/known limits): DSL shape and allowlist table; compiler validates again; consent wraps the tree; args-only values and typed casts; window semantics; exact string match and the `İstanbul` vs `Istanbul` hand-off to Phase 4; the cart/order simplification; limits and why; error text bounded; schema cannot express limits. Rejected: LLM-written SQL or a SQL parser/allowlist over SQL; a generic query-builder dependency; consent as a DSL field; `now()` in SQL (untestable boundary); calendar-day windows (DST); `ILIKE`/`LIKE` operators (wildcard and ReDoS-style cost); deduplicated args.
- [ ] **Step 3: Update** `DECISIONS.md`, `README.md`, the design doc line. Run `make scrub-sessions` and `make test 2>&1 | tail -30`. Expected: clean and green.
- [ ] **Step 4: Commit** docs (`docs(segment): record the segment DSL decisions (ADR-0004)`).
- [ ] **Step 5: Whole-branch review** by a fresh reviewer on the most capable model (security-critical), briefed with this plan's Review Focus, the diff `main...HEAD`, and instructed to try to break injection, consent and limits. Fix each finding test-first (RED seen), one commit per fix (`fix(segment): ...`), then record findings and outcomes in the notes.
- [ ] **Step 6: Final evidence** `make test-backend` and `go test -race -count=1 ./... ` output shown; owner exports the session to `ai-sessions/03-phase-3-segment-dsl.md`; scan, add the README row, commit (`docs: add scrubbed Phase 3 session export`). Merge to `main` only after the owner approves; no push.
