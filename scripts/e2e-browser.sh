#!/bin/sh
# Browser end-to-end tests (Playwright, e2e/): starts the stack in its OWN compose
# project (composer-e2e: own containers, volume, database and host ports), runs
# the suite against it and removes the project with its volume afterwards.
#
# It never touches the development stack: every docker compose call below names
# the project, the project name is a constant, and the ports are checked against
# the ones a development stack uses (the defaults and whatever FRONTEND_PORT,
# SERVER_PORT, POSTGRES_PORT, MOCK_PORT and POSTGRES_TEST_PORT say) before
# anything starts. .env is not read by compose here (--env-file /dev/null), so a
# real ANTHROPIC_API_KEY in it can never reach this stack.
#
# Environment: E2E_FRONTEND_PORT (28081), E2E_SERVER_PORT (28080),
# E2E_POSTGRES_PORT (25432), E2E_MOCK_PORT (29090); E2E_REPEAT=N runs the whole
# suite N times; E2E_KEEP=1 leaves the project up; E2E_GREP=<pattern> selects
# tests; E2E_CHECK_ONLY=1 runs the safety checks and stops. Extra arguments go to
# `playwright test`.
set -eu
cd "$(dirname "$0")/.."

PROJECT=composer-e2e
DB=composer_e2e
die() { echo "e2e-browser: $1" >&2; exit 2; }

[ "${E2E_PROJECT:-$PROJECT}" = "$PROJECT" ] || die "E2E_PROJECT must be $PROJECT (got '$E2E_PROJECT'): this script only manages that compose project"

FRONTEND_P=$(sh scripts/env-get.sh E2E_FRONTEND_PORT 28081)
SERVER_P=$(sh scripts/env-get.sh E2E_SERVER_PORT 28080)
POSTGRES_P=$(sh scripts/env-get.sh E2E_POSTGRES_PORT 25432)
MOCK_P=$(sh scripts/env-get.sh E2E_MOCK_PORT 29090)

# Ports a development stack (or the test database) may be using.
DEV_PORTS="8080 8081 5432 5433 9090 $(sh scripts/env-get.sh FRONTEND_PORT 8081) $(sh scripts/env-get.sh SERVER_PORT 8080) $(sh scripts/env-get.sh POSTGRES_PORT 5432) $(sh scripts/env-get.sh MOCK_PORT 9090) $(sh scripts/env-get.sh POSTGRES_TEST_PORT 5433)"
seen=""
for p in $FRONTEND_P $SERVER_P $POSTGRES_P $MOCK_P; do
  case "$p" in ''|*[!0-9]*) die "port '$p' is not a number" ;; esac
  for d in $DEV_PORTS; do
    [ "$p" != "$d" ] || die "port $p is a development stack port: set E2E_FRONTEND_PORT, E2E_SERVER_PORT, E2E_POSTGRES_PORT and E2E_MOCK_PORT to free ports"
  done
  case " $seen " in *" $p "*) die "port $p is used twice among the E2E_*_PORT values" ;; esac
  seen="$seen $p"
done
[ "${E2E_CHECK_ONLY:-}" != "1" ] || { echo "e2e-browser: checks ok (project $PROJECT, ports $FRONTEND_P $SERVER_P $POSTGRES_P $MOCK_P)"; exit 0; }

# Everything compose reads comes from here, never from .env.
export COMPOSE_PROJECT_NAME=$PROJECT
export FRONTEND_PORT=$FRONTEND_P SERVER_PORT=$SERVER_P POSTGRES_PORT=$POSTGRES_P MOCK_PORT=$MOCK_P
export POSTGRES_DB=$DB POSTGRES_USER=composer POSTGRES_PASSWORD=composer
export LLM_MODE=mock ANTHROPIC_API_KEY=
export MOCK_RATE_LIMIT_RATE=0 MOCK_SERVER_ERROR_RATE=0 MOCK_DELAY_RATE=0
export SEED_FORCE= SEED_USERS=5000 SEED_RNG=42
export E2E_PROJECT=$PROJECT E2E_DB=$DB E2E_BASE_URL="http://127.0.0.1:$FRONTEND_P"
export E2E_REPO_ROOT=$PWD

compose() { docker compose -p "$PROJECT" --env-file /dev/null "$@"; }

# Ports must be free, unless they are held by this very project (E2E_KEEP=1 reuse).
if command -v nc >/dev/null 2>&1 && [ -z "$(compose ps -q 2>/dev/null)" ]; then
  for p in $FRONTEND_P $SERVER_P $POSTGRES_P $MOCK_P; do
    ! nc -z 127.0.0.1 "$p" >/dev/null 2>&1 || die "port $p is already in use on this machine: choose another E2E_*_PORT"
  done
fi

# Runs on every exit. When the script is failing (the stack did not come up, or a
# test failed) the logs are read first: the project is removed right after, and on
# a CI runner nothing else would say why.
teardown() {
  status=$?
  if [ "$status" -ne 0 ]; then
    compose ps -a >&2 2>/dev/null || true
    compose logs --no-color --tail 100 >&2 2>/dev/null || true
  fi
  if [ "${E2E_KEEP:-}" = "1" ]; then
    echo "e2e-browser: leaving project $PROJECT up (E2E_KEEP=1); remove it with: docker compose -p $PROJECT --env-file /dev/null down -v"
  else
    compose down -v --remove-orphans >/dev/null 2>&1 || true
  fi
}
trap teardown EXIT

[ "${E2E_KEEP:-}" = "1" ] || compose down -v --remove-orphans >/dev/null 2>&1 || true

if [ ! -f e2e/node_modules/.package-lock.json ] || [ e2e/package-lock.json -nt e2e/node_modules/.package-lock.json ]; then
  echo "e2e-browser: installing e2e dependencies (npm ci)..."
  (cd e2e && npm ci --no-audit --no-fund)
fi
(cd e2e && npx playwright install chromium)

echo "e2e-browser: starting project $PROJECT (frontend $FRONTEND_P, server $SERVER_P, postgres $POSTGRES_P, mock $MOCK_P)..."
compose up -d --build --wait

runs=${E2E_REPEAT:-1}
passed=0
i=1
while [ "$i" -le "$runs" ]; do
  echo "e2e-browser: run $i of $runs"
  if (cd e2e && npx playwright test ${E2E_GREP:+--grep "$E2E_GREP"} "$@"); then
    passed=$((passed + 1))
  elif [ "$runs" -gt 1 ]; then
    rm -rf "e2e/test-results-run$i" && cp -R e2e/test-results "e2e/test-results-run$i" 2>/dev/null || true
  fi
  i=$((i + 1))
done
[ "$runs" -eq 1 ] || echo "e2e-browser: $passed of $runs runs passed"
[ "$passed" -eq "$runs" ] || exit 1
