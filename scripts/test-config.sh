#!/bin/sh
# Checks the configuration plumbing that a single machine never exercises:
# overridable host ports (compose, make, e2e read the same variables, from the
# environment or .env) and the race-detector fallback of `make test`.
# Needs docker compose (config only, no containers) and go. Never reads .env.
set -u
cd "$(dirname "$0")/.."
# Overrides already exported in this shell would decide the checks below.
unset POSTGRES_PORT SERVER_PORT MOCK_PORT POSTGRES_TEST_PORT FRONTEND_PORT SEED_FORCE TEST_DATABASE_URL
fail=0
ok() { echo "ok:   $1"; }
bad() { echo "FAIL: $1"; fail=1; }
has() { case "$2" in *"$3"*) ok "$1" ;; *) bad "$1 (want '$3')" ;; esac; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# 1. compose publishes the overridden host ports; container ports stay.
cfg=$(ANTHROPIC_API_KEY= POSTGRES_PORT=15432 SERVER_PORT=18080 MOCK_PORT=19090 POSTGRES_TEST_PORT=15433 FRONTEND_PORT=18090 \
  docker compose --env-file /dev/null --profile test config 2>/dev/null | awk '/published:/ {printf "%s ", $2}')
for p in 15432 18080 19090 15433 18090; do has "compose publishes $p" "$cfg" "\"$p\""; done

# 1b. compose passes SEED_FORCE on, and waits longer than the server can take to stop.
full=$(ANTHROPIC_API_KEY= SEED_FORCE=1 docker compose --env-file /dev/null config 2>/dev/null | grep -E 'SEED_FORCE|stop_grace_period')
has "compose passes SEED_FORCE to the seed job" "$full" 'SEED_FORCE: "1"'
has "stop grace covers dispatcher (15s) and HTTP (10s) shutdown" "$full" "stop_grace_period: 30s"

# env-get finds the repository's .env from any working directory.
mkdir -p "$tmp/repo/scripts" && cp scripts/env-get.sh "$tmp/repo/scripts/" && printf 'SERVER_PORT=38080\n' > "$tmp/repo/.env"
[ "$(cd "$tmp" && sh repo/scripts/env-get.sh SERVER_PORT 8080)" = "38080" ] && ok "env-get works from another directory" || bad "env-get works from another directory"

# 2. env-get: environment wins over the file, the file over the default.
printf 'POSTGRES_PORT=25432\n# SERVER_PORT=1\nMOCK_PORT=\n' > "$tmp/env"
get() { ENV_FILE="$tmp/env" sh scripts/env-get.sh "$@" 2>/dev/null; }
[ "$(get POSTGRES_PORT 5432)" = "25432" ] && ok "env-get reads the file" || bad "env-get reads the file"
[ "$(POSTGRES_PORT=35432 get POSTGRES_PORT 5432)" = "35432" ] && ok "environment wins" || bad "environment wins"
[ "$(get SERVER_PORT 8080)" = "8080" ] && ok "commented line falls to the default" || bad "commented line falls to the default"
[ "$(get MOCK_PORT 9090)" = "9090" ] && ok "empty value falls to the default" || bad "empty value falls to the default"

printf 'SERVER_PORT=28080   # my api port\r\n' > "$tmp/env"
[ "$(get SERVER_PORT 8080)" = "28080" ] && ok "inline comment and CRLF are ignored" || bad "inline comment and CRLF are ignored"
printf 'POSTGRES_PORT=25432\n' > "$tmp/env"

# 3. make uses them.
out=$(ENV_FILE="$tmp/env" POSTGRES_TEST_PORT=15433 make -n seed test-backend 2>/dev/null)
has "make seed uses POSTGRES_PORT from the env file" "$out" "127.0.0.1:25432/composer"
has "make test-backend uses POSTGRES_TEST_PORT" "$out" "127.0.0.1:15433/postgres"
has "make test-backend never uses the test cache" "$out" "go test -count=1"

# 4. -race is used with a working C compiler, skipped loudly without one.
has "race flag with a C compiler" "$(sh scripts/race-flag.sh 2>/dev/null)" "-race"
flags=$(CC=/nonexistent-cc sh scripts/race-flag.sh 2>"$tmp/err")
[ $? -eq 0 ] && [ -z "$flags" ] && ok "no C compiler: no -race, no failure" || bad "no C compiler: no -race, no failure"
has "no C compiler: visible warning" "$(cat "$tmp/err")" "WARNING"
CC=/nonexistent-cc REQUIRE_RACE=1 sh scripts/race-flag.sh >/dev/null 2>&1 && bad "REQUIRE_RACE fails without a compiler" || ok "REQUIRE_RACE fails without a compiler"
exit $fail
