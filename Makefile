# Compatible with GNU Make 3.81 (macOS default): no .ONESHELL, no $(file ...).
.PHONY: help up down logs eval-live test test-scripts test-backend test-frontend frontend-install test-proxy e2e e2e-browser seed scrub-sessions

# Host ports and dev database credentials: environment, then .env, then default
# (the same values docker compose uses).
env = $(shell sh scripts/env-get.sh $(1) $(2))
POSTGRES_PORT := $(call env,POSTGRES_PORT,5432)
POSTGRES_TEST_PORT := $(call env,POSTGRES_TEST_PORT,5433)
POSTGRES_USER := $(call env,POSTGRES_USER,composer)
POSTGRES_PASSWORD := $(call env,POSTGRES_PASSWORD,composer)
POSTGRES_DB := $(call env,POSTGRES_DB,composer)

help:
	@echo "make up              start the full stack (docker compose up --build)"
	@echo "make down            stop the stack AND DELETE the database volume"
	@echo "make logs            follow the logs of all services"
	@echo "make test            script, backend and frontend tests (no API key needed)"
	@echo "make eval-live       BILLED: real-model evaluation (EVAL_OUT=..., EVAL_MAX_USD=3)"
	@echo "make test-scripts    shell script tests only"
	@echo "make test-backend    Go tests against a throwaway Postgres"
	@echo "make test-frontend   vitest (installs npm dependencies when needed)"
	@echo "make test-proxy      check the nginx image: SSE, limits, headers, recreated backend"
	@echo "make e2e             full flow through the running stack (make up first)"
	@echo "make e2e-browser      Playwright flows in Chromium against its own stack (project composer-e2e, never the dev stack)"
	@echo "make seed            wipe and reseed the dev database (SEED_FORCE=1)"
	@echo "make scrub-sessions  check ai-sessions/ for secrets and personal data"

up:
	docker compose up --build

down:
	docker compose down -v

logs:
	docker compose logs -f

# Tests must never need a real ANTHROPIC_API_KEY.
test: test-scripts test-backend test-frontend

test-scripts:
	@sh scripts/test-scrub.sh
	@sh scripts/test-config.sh

TEST_DATABASE_URL ?= postgres://composer:composer@127.0.0.1:$(POSTGRES_TEST_PORT)/postgres?sslmode=disable
# Extra flags for go test. -count=1 (no cached results) and, when possible, -race
# are always added.
GOTESTFLAGS ?=

test-backend:
	@docker compose --profile test up -d --wait postgres-test
	@race=$$(sh scripts/race-flag.sh) || exit 1; cd backend && go vet -tags live ./internal/llm && TEST_DATABASE_URL='$(TEST_DATABASE_URL)' go test -count=1 $$race $(GOTESTFLAGS) ./... > ../.test-backend.log 2>&1; s=$$?; tail -40 ../.test-backend.log; exit $$s

# BILLED. Calls the real API with the key from the environment or .env; the
# recipe is silent so the key is never echoed. Not part of test or CI.
EVAL_MAX_USD ?= 3
EVAL_RUNS ?= 3
EVAL_HOLDOUT ?=
EVAL_MODELS ?=
EVAL_OUT ?=
eval-live:
	@test -n '$(EVAL_OUT)' || { echo "set EVAL_OUT=<result file>" >&2; exit 2; }
	@cd backend && ANTHROPIC_API_KEY="$$(sh ../scripts/env-get.sh ANTHROPIC_API_KEY '')" \
		EVAL_OUT='$(abspath $(EVAL_OUT))' EVAL_MAX_USD='$(EVAL_MAX_USD)' EVAL_RUNS='$(EVAL_RUNS)' \
		EVAL_HOLDOUT='$(EVAL_HOLDOUT)' EVAL_MODELS='$(EVAL_MODELS)' EVAL_COMMIT="$$(git rev-parse --short HEAD)" \
		go test -count=1 -tags live -run 'Live_Eval$$' -v -timeout 60m ./internal/llm

# Installs dependencies only when node_modules is missing or older than the lockfile.
frontend-install: frontend/node_modules/.package-lock.json

frontend/node_modules/.package-lock.json: frontend/package-lock.json
	@echo "installing frontend dependencies (npm ci)..."
	@cd frontend && npm ci --no-audit --no-fund

test-frontend: frontend-install
	@cd frontend && npm test > ../.test-frontend.log 2>&1; s=$$?; tail -40 ../.test-frontend.log; exit $$s

# Needs docker: builds the frontend image and checks that nginx streams SSE unbuffered.
test-proxy:
	@sh scripts/test-proxy-sse.sh

# Needs the stack up (make up, or docker compose up -d --build).
e2e:
	@sh scripts/e2e-smoke.sh

# Browser tests (Playwright, e2e/). Own compose project and ports, so the dev stack
# and its data are never touched; see scripts/e2e-browser.sh for E2E_REPEAT, E2E_KEEP, E2E_GREP.
e2e-browser:
	@sh scripts/test-e2e-browser.sh
	@sh scripts/e2e-browser.sh

DEV_DATABASE_URL ?= postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@127.0.0.1:$(POSTGRES_PORT)/$(POSTGRES_DB)?sslmode=disable

seed:
	@docker compose up -d --wait postgres
	@cd backend && DATABASE_URL='$(DEV_DATABASE_URL)' SEED_FORCE=1 go run ./cmd/seed

scrub-sessions:
	@sh scripts/scrub-sessions.sh
