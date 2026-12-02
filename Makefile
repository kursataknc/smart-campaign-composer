# Compatible with GNU Make 3.81 (macOS default): no .ONESHELL, no $(file ...).
.PHONY: help up down logs test test-scripts test-backend test-frontend frontend-install test-proxy e2e seed scrub-sessions

help:
	@echo "make up              start the full stack (docker compose up --build)"
	@echo "make down            stop the stack and remove volumes"
	@echo "make test            run backend + frontend tests (no API key needed)"
	@echo "make seed            wipe and reseed the dev database (SEED_FORCE=1)"
	@echo "make scrub-sessions  check ai-sessions/ for secrets and personal data"

up:
	docker compose up --build

down:
	docker compose down -v

logs:
	docker compose logs -f

# Filled in as phases land. Tests must never need a real ANTHROPIC_API_KEY.
test: test-scripts test-backend test-frontend

test-scripts:
	@sh scripts/test-scrub.sh

TEST_DATABASE_URL ?= postgres://composer:composer@127.0.0.1:5433/postgres?sslmode=disable

test-backend:
	@docker compose --profile test up -d --wait postgres-test
	@cd backend && TEST_DATABASE_URL='$(TEST_DATABASE_URL)' go test ./... > ../.test-backend.log 2>&1; s=$$?; tail -40 ../.test-backend.log; exit $$s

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

DEV_DATABASE_URL ?= postgres://composer:composer@127.0.0.1:5432/composer?sslmode=disable

seed:
	@docker compose up -d --wait postgres
	@cd backend && DATABASE_URL='$(DEV_DATABASE_URL)' SEED_FORCE=1 go run ./cmd/seed

scrub-sessions:
	@sh scripts/scrub-sessions.sh
