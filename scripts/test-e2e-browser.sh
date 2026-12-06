#!/bin/sh
# Safety checks of scripts/e2e-browser.sh that need no docker: it must refuse
# to touch anything but the composer-e2e project and a development stack's ports.
set -u
cd "$(dirname "$0")/.."
fail=0
ok() { echo "ok:   $1"; }
bad() { echo "FAIL: $1"; fail=1; }
run() { env -i PATH="$PATH" HOME="$HOME" E2E_CHECK_ONLY=1 ENV_FILE=/dev/null "$@" sh scripts/e2e-browser.sh 2>&1; }
refuses() { # name expected-text env...
  name=$1; want=$2; shift 2
  out=$(run "$@"); code=$?
  [ "$code" = 2 ] && case "$out" in *"$want"*) ok "$name" ;; *) bad "$name: wrong message: $out" ;; esac || { [ "$code" = 2 ] || bad "$name: exit $code, want 2: $out"; }
}
refuses "another compose project is refused" "must be composer-e2e" E2E_PROJECT=insiderone
refuses "the dev frontend port 8081 is refused" "development stack port" E2E_FRONTEND_PORT=8081
refuses "the dev server port 8080 is refused" "development stack port" E2E_SERVER_PORT=8080
refuses "the dev postgres port 5432 is refused" "development stack port" E2E_POSTGRES_PORT=5432
refuses "the test postgres port 5433 is refused" "development stack port" E2E_MOCK_PORT=5433
refuses "a port that FRONTEND_PORT (a changed dev port) uses is refused" "development stack port" FRONTEND_PORT=18081
refuses "a repeated port is refused" "used twice" E2E_SERVER_PORT=18081
refuses "a non-numeric port is refused" "not a number" E2E_MOCK_PORT=abc
out=$(run); code=$?
[ "$code" = 0 ] && case "$out" in *"project composer-e2e"*) ok "the defaults pass the checks" ;; *) bad "defaults: $out" ;; esac || { [ "$code" = 0 ] || bad "defaults: exit $code: $out"; }
[ "$fail" = 0 ] && echo "all e2e-browser safety checks passed"
exit $fail
