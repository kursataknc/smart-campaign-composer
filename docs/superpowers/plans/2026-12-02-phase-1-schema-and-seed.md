# Phase 1: Schema, Migrations and Seed Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Go module that applies Postgres migrations and seeds ~5000 deterministic fake users with consents, orders and cart events, runnable by `make seed` and by compose.

**Architecture:** Plain SQL migrations embedded in the binary and applied by a ~50-line runner (no migration framework). Seed data comes from a pure, deterministic generator (`seeddata.Generate`) separate from the DB writer (`store.SeedAll`, pgx `CopyFrom`). Tests run against a real throwaway Postgres.

**Tech Stack:** Go 1.27, `github.com/jackc/pgx/v5`, Postgres 17, docker compose.

**Spec:** `docs/superpowers/specs/2026-12-02-smart-campaign-composer-design.md` (Data model, Segment DSL, Testing). Rules: `CLAUDE.md`.

## Global Constraints
- Go module name `smartcampaign` under `backend/`; `go 1.27` in `go.mod`.
- Makefile stays GNU Make 3.81 compatible. English code, comments and commits; Conventional Commits with scopes `store`, `seed`, `docker`, `docs`; commit body ends with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`.
- Tests never need network or `ANTHROPIC_API_KEY`; the database is real, never mocked.
- Time is never read from `time.Now()` inside logic: the generator takes `Now` in its config.
- Channels are exactly `sms` and `email`. SMS limit 160 runes, email subject 80 (used from Phase 4; seed must make long names possible).
- Do not push. Run `make scrub-sessions` before every commit.

## Review Focus
1. Seed run twice must not duplicate or fail (truncate-and-reload, same counts).
2. Emails and phones are unique; a user with `sms` granted always has a phone; `email` granted always has an email.
3. Some users have long first names (>= 20 runes) and Turkish characters (ş ğ ı İ ö ü ç) so Phase 4 limit tests have real data.
4. Users with no orders and no cart events exist; users with revoked consent exist for each channel.
5. All timestamps derive from the injected `Now` (same `Now` gives byte-identical dataset; different `Now` shifts it).

---

### Task 1: Module, config and test database plumbing

**Files:**
- Create: `backend/go.mod`, `backend/internal/config/config.go`, `backend/internal/config/config_test.go`, `backend/internal/testdb/testdb.go`
- Modify: `docker-compose.yml` (add `postgres-test` service), `Makefile` (`test-backend`), `.env.example` (`TEST_DATABASE_URL`)

**Interfaces:**
- Produces: `config.Config{DatabaseURL string; SeedUsers int; SeedRNG int64}`; `config.Load() (Config, error)` reads `DATABASE_URL`, `SEED_USERS` (default 5000), `SEED_RNG` (default 42); missing `DATABASE_URL` is an error.
- Produces: `testdb.New(t *testing.T) *pgxpool.Pool`: creates a fresh database `t_<random>` on the server in `TEST_DATABASE_URL`, applies migrations once Task 2 exists (until then returns the empty DB), registers cleanup that closes the pool and drops the database. Skips with `t.Skip` only when `TEST_DATABASE_URL` is unset AND `CI_ALLOW_SKIP=1`; otherwise fails loudly.

- [ ] **Step 1: Write failing test** `TestLoad_defaults`, `TestLoad_missingDatabaseURL` in `config_test.go` (use `t.Setenv`); assert defaults 5000 and 42.
- [ ] **Step 2: Run** `cd backend && go test ./internal/config/ 2>&1 | tail -20`. Expected: FAIL (package missing).
- [ ] **Step 3: Implement** `config.Load` (stdlib only), `go mod init smartcampaign`, `go get github.com/jackc/pgx/v5`.
- [ ] **Step 4: Compose** add `postgres-test`: same image, profile `test`, port `127.0.0.1:5433:5432`, `tmpfs: /var/lib/postgresql/data`, healthcheck as `postgres`. `make test-backend` becomes: `docker compose --profile test up -d --wait postgres-test`, then `cd backend && TEST_DATABASE_URL=postgres://composer:composer@127.0.0.1:5433/postgres?sslmode=disable go test ./... 2>&1 | tail -40`.
- [ ] **Step 5: Implement** `testdb.New`; add a smoke test `TestNew_connects` that pings.
- [ ] **Step 6: Verify** `make test-backend`. Expected: `ok` for config and testdb.
- [ ] **Step 7: Commit** `chore(store): add go module, config loader and throwaway test database helper`.

### Task 2: Migration runner

**Files:**
- Create: `backend/migrations/embed.go` (`package migrations`, `//go:embed *.sql`, `var FS embed.FS`), `backend/internal/store/migrate.go`, `backend/internal/store/migrate_test.go` (tests use an in-memory `fstest.MapFS`, no fixture SQL files).
- Modify: `backend/internal/testdb/testdb.go` (apply `migrations.FS` in `New`).

**Interfaces:**
- Produces: `store.Migrate(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) error`. Applies `NNNN_name.sql` files in lexical order, each in its own transaction, recording version in `schema_migrations(version text primary key, applied_at timestamptz)`. Already-applied files are skipped; a failing file rolls back and returns an error naming the file. Concurrent runs are serialized with `pg_advisory_lock`.

- [ ] **Step 1: Write failing tests** with `fstest.MapFS`: `TestMigrate_appliesInOrder`, `TestMigrate_idempotent` (second run applies nothing), `TestMigrate_failureRollsBackAndNamesFile` (bad SQL in 0002 leaves 0001 applied, 0002 absent, error contains `0002`).
- [ ] **Step 2: Run** `make test-backend`. Expected: FAIL.
- [ ] **Step 3: Implement** `Migrate` as described; wire `migrations.FS` into `testdb.New`.
- [ ] **Step 4: Verify** `make test-backend`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): add embedded SQL migration runner`.

### Task 3: Schema migration 0001

**Files:**
- Create: `backend/migrations/0001_init.sql`, `backend/internal/store/schema_test.go`

**Interfaces:**
- Produces tables (all `snake_case`; `timestamptz` for every time column):
  - enums `channel('sms','email')`, `campaign_status('draft','approved','sending','completed','cancelled')`, `message_status('queued','sending','sent','failed','skipped')`, `consent_status('granted','revoked')`, `cart_event_type('added','removed')`.
  - `users(id bigint pk, first_name text not null, last_name text not null, email text not null unique, phone text unique, city text not null, language text not null default 'tr', created_at timestamptz not null)`.
  - `channel_consents(user_id bigint references users on delete cascade, channel channel, status consent_status not null, updated_at timestamptz not null, primary key(user_id, channel))`.
  - `orders(id bigint generated always as identity pk, user_id bigint references users on delete cascade, total numeric(12,2) not null check (total >= 0), placed_at timestamptz not null)` + index `(user_id, placed_at)`.
  - `cart_events(id bigint generated always as identity pk, user_id bigint references users on delete cascade, product_id text not null, category text not null, event_type cart_event_type not null, occurred_at timestamptz not null)` + index `(user_id, occurred_at)`.
  - `campaigns(id uuid pk default gen_random_uuid(), brief text not null, status campaign_status not null default 'draft', segment_rule jsonb, segment_size int, llm_model text, created_at timestamptz not null default now(), approved_at timestamptz)`.
  - `campaign_contents(id bigint identity pk, campaign_id uuid references campaigns on delete cascade, channel channel, revision int not null, subject text, body text not null, source text not null check (source in ('llm','human_edit')), validation jsonb, created_at timestamptz not null default now(), unique(campaign_id, channel, revision))`.
  - `llm_calls(id bigint identity pk, campaign_id uuid references campaigns on delete set null, kind text not null check (kind in ('segment','content')), model text not null, raw_response jsonb, validation_errors jsonb, repaired boolean not null default false, input_tokens int, output_tokens int, latency_ms int, created_at timestamptz not null default now())`.
  - `messages(id bigint identity pk, campaign_id uuid references campaigns on delete cascade, user_id bigint references users, channel channel, rendered_subject text, rendered_body text not null, status message_status not null default 'queued', attempts int not null default 0, next_attempt_at timestamptz not null default now(), locked_until timestamptz, idempotency_key text not null unique, provider_message_id text, last_error text, created_at timestamptz not null default now(), sent_at timestamptz, unique(campaign_id, user_id, channel))` + partial index `(channel, next_attempt_at) where status = 'queued'`.
  - `message_attempts(id bigint identity pk, message_id bigint references messages on delete cascade, attempt_no int not null, outcome text not null, http_status int, latency_ms int, error text, at timestamptz not null default now())`.

- [ ] **Step 1: Write failing tests** in `schema_test.go` using `testdb.New`: `TestSchema_messagesUniquePerCampaignUserChannel` (second identical insert errors with SQLSTATE 23505), `TestSchema_consentPrimaryKey`, `TestSchema_duplicateEmailRejected`, `TestSchema_negativeOrderTotalRejected`, `TestSchema_idempotencyKeyUnique`, `TestSchema_queuedPartialIndexExists` (query `pg_indexes`).
- [ ] **Step 2: Run** `make test-backend`. Expected: FAIL (relations missing).
- [ ] **Step 3: Write** `0001_init.sql` per the Interfaces block.
- [ ] **Step 4: Verify** `make test-backend`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): add initial schema migration with delivery constraints`.

### Task 4: Deterministic seed generator

**Files:**
- Create: `backend/internal/seeddata/seeddata.go`, `backend/internal/seeddata/names.go` (static name/city/category lists), `backend/internal/seeddata/seeddata_test.go`

**Interfaces:**
- Produces:
  - `type Config struct{ Users int; Seed int64; Now time.Time }`
  - `type User struct{ ID int64; FirstName, LastName, Email string; Phone *string; City, Language string; CreatedAt time.Time }`
  - `type Consent struct{ UserID int64; Channel string; Status string; UpdatedAt time.Time }`
  - `type Order struct{ UserID int64; Total float64; PlacedAt time.Time }`
  - `type CartEvent struct{ UserID int64; ProductID, Category, EventType string; OccurredAt time.Time }`
  - `type Dataset struct{ Users []User; Consents []Consent; Orders []Order; CartEvents []CartEvent }`
  - `func Generate(cfg Config) Dataset` (pure; uses `math/rand/v2` PCG seeded from `cfg.Seed`; no wall clock).
- Distributions (pinned): city weights Istanbul 30%, Ankara 12%, Izmir 10%, others spread over 12 more Turkish cities; language `tr` 92%, `en` 8%; every user gets exactly one consent row per channel (`sms` granted 70%, `email` granted 85%, rest `revoked`); phone present for 95% of users and always when sms granted, format `+905XXXXXXXXX`; email `firstname.lastname<id>@example.test` (ascii-folded); 0-6 orders per user spread over last 365 days, 25% of users have none; 60% of users have 1-4 `added` cart events in the last 90 days, of those about half also have an order in the last 30 days; 3% of users get a first name of 20-30 runes; Turkish characters appear in names for >= 30% of users.

- [ ] **Step 1: Write failing tests**: `TestGenerate_deterministic` (same cfg equal via `reflect.DeepEqual`; different `Seed` differs), `TestGenerate_nowShiftsTimestamps`, `TestGenerate_uniqueEmailsAndPhones`, `TestGenerate_consentInvariants` (two rows per user; sms granted implies phone non-nil), `TestGenerate_hasLongAndTurkishNames` (>= 1% names >= 20 runes; some contain `ş`), `TestGenerate_hasUsersWithoutHistory`, `TestGenerate_hasRevokedPerChannel`, `TestGenerate_sampleBriefAudience`: count users with city Istanbul, an `added` event within 30 days of `Now`, no order within 30 days, sms granted; assert count >= 50 at `Users: 5000`.
- [ ] **Step 2: Run** `cd backend && go test ./internal/seeddata/ 2>&1 | tail -20`. Expected: FAIL.
- [ ] **Step 3: Implement** `Generate` with the pinned distributions; ascii-fold only for the email local part.
- [ ] **Step 4: Verify** same command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(seed): add deterministic fake dataset generator`.

### Task 5: DB writer and `cmd/seed`

**Files:**
- Create: `backend/internal/store/seed.go`, `backend/internal/store/seed_test.go`, `backend/cmd/seed/main.go`
- Modify: `Makefile` (`seed` target)

**Interfaces:**
- Consumes: `seeddata.Dataset`, `store.Migrate`, `config.Load`.
- Produces: `store.SeedAll(ctx context.Context, pool *pgxpool.Pool, ds seeddata.Dataset) error`: in one transaction `TRUNCATE users, channel_consents, orders, cart_events, campaigns, campaign_contents, llm_calls, messages, message_attempts RESTART IDENTITY CASCADE`, then `CopyFrom` for each table. `cmd/seed`: load config, connect, `Migrate(migrations.FS)`, `Generate` with `Now: time.Now().UTC()`, `SeedAll`, log counts.

- [ ] **Step 1: Write failing tests** with `testdb.New`: `TestSeedAll_loadsCounts` (row counts equal dataset lengths), `TestSeedAll_twiceSameCounts` (run twice, no error, same counts), `TestSeedAll_sampleBriefAudienceInDB` (run the sample-brief predicate as plain SQL in the test and assert >= 50; this is a test query, not production segment code).
- [ ] **Step 2: Run** `make test-backend`. Expected: FAIL.
- [ ] **Step 3: Implement** `SeedAll` and `cmd/seed/main.go`. `make seed`: `cd backend && DATABASE_URL=postgres://composer:composer@127.0.0.1:5432/composer?sslmode=disable go run ./cmd/seed` (compose `postgres` must be up: target runs `docker compose up -d --wait postgres` first).
- [ ] **Step 4: Verify** `make test-backend`, then `make seed` twice. Expected: PASS; logs show 5000 users both times.
- [ ] **Step 5: Commit** `feat(seed): add seed loader and cmd/seed`.

### Task 6: Compose integration, docs and phase wrap-up

**Files:**
- Create: `backend/Dockerfile`, `docs/adr/0002-schema-and-seed.md`
- Modify: `docker-compose.yml` (add one-shot `seed` service depending on healthy `postgres`), `DECISIONS.md`, `README.md` (architecture + data model summary), `ai-sessions/README.md` (Phase 1 row), `.env.example` if needed

**Interfaces:**
- Consumes: `cmd/seed`.
- Produces: `docker compose up` yields a migrated, seeded database (service `seed` exits 0). Dockerfile is multi-stage (`golang:1.27-alpine` builder, `alpine` runtime) building all `cmd/*` binaries into one image.

- [ ] **Step 1: Check base images exist** `docker manifest inspect golang:1.27-alpine`. If missing, use the newest available `golang` alpine tag and note it in ADR-0002.
- [ ] **Step 2: Write** Dockerfile and `seed` service (`restart: "no"`, `DATABASE_URL` pointing at `postgres:5432`).
- [ ] **Step 3: Verify** `docker compose down -v && docker compose up --build seed`. Expected: seed exits 0; then `docker compose exec postgres psql -U composer -c "select count(*) from users"` returns 5000.
- [ ] **Step 4: Write** ADR-0002 (schema decisions: separate `channel_consents`, runner instead of framework, `messages` as queue, revisioned contents, seed distributions and why Istanbul/cart-30d guarantees a non-trivial audience); add the DECISIONS row; update README and `ai-sessions/README.md`.
- [ ] **Step 5: Run** `make test`, `make scrub-sessions`, `git status`. Expected: all clean.
- [ ] **Step 6: Commit** `feat(docker): seed database on compose up` and `docs: record schema and seed decisions (ADR-0002)` as two commits.

---

## Self-Review Notes
- Spec coverage for Phase 1: data model (Task 3), seed incl. cart events and consents (Task 4-5), one-command setup with seed (Task 6), real-Postgres testing (Task 1). Mock provider, DSL, LLM, queue, API and frontend are later phases by design.
- Type consistency: `Dataset`, `Config`, `Migrate(ctx, pool, fsys)` and `SeedAll(ctx, pool, ds)` signatures are used identically across tasks.
- Review Focus items map to tests: 1 to `TestSeedAll_twiceSameCounts`, 2 to `TestGenerate_uniqueEmailsAndPhones` and `TestGenerate_consentInvariants`, 3 to `TestGenerate_hasLongAndTurkishNames`, 4 to `TestGenerate_hasUsersWithoutHistory` and `TestGenerate_hasRevokedPerChannel`, 5 to `TestGenerate_deterministic` and `TestGenerate_nowShiftsTimestamps`.
