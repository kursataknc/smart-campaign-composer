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
refuses "a port that FRONTEND_PORT (a changed dev port) uses is refused" "development stack port" FRONTEND_PORT=28081
refuses "a repeated port is refused" "used twice" E2E_SERVER_PORT=28081
refuses "a non-numeric port is refused" "not a number" E2E_MOCK_PORT=abc
out=$(run); code=$?
[ "$code" = 0 ] && case "$out" in *"project composer-e2e"*) ok "the defaults pass the checks" ;; *) bad "defaults: $out" ;; esac || { [ "$code" = 0 ] || bad "defaults: exit $code: $out"; }
# The artifact guard: what a failed CI run uploads must not carry a key or a credential header.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
key=$(printf 'sk-ant-%s' abcdefghijklmnopqrstuvwxyz0123456789)
guard() { sh scripts/e2e-artifacts-guard.sh "$@" >/dev/null 2>&1; }
mkdir "$tmp/clean" && echo "ordinary page text" > "$tmp/clean/a.txt"
guard "$tmp/clean" && ok "a clean artifact directory passes" || bad "a clean directory was refused"
mkdir "$tmp/key" && echo "token $key" > "$tmp/key/a.txt"
guard "$tmp/key" && bad "a key in a text file passed" || ok "a key in a text file is refused"
mkdir "$tmp/zipped" "$tmp/zsrc" && echo "token $key" > "$tmp/zsrc/trace.network" && (cd "$tmp/zsrc" && zip -q ../zipped/trace.zip trace.network)
guard "$tmp/zipped" && bad "a key inside a trace zip passed" || ok "a key inside a trace zip is refused"
mkdir "$tmp/hdr" && echo '{"headers":{"Authorization": "Bearer abc"}}' > "$tmp/hdr/a.json"
guard "$tmp/hdr" && bad "an authorization header passed" || ok "an authorization header is refused"
# Playwright traces store headers as {"name": ..., "value": ...} pairs, not as "Name: value".
mkdir "$tmp/har" && echo '{"headers":[{"name":"authorization","value":"Bearer abc"}]}' > "$tmp/har/a.network"
guard "$tmp/har" && bad "a HAR-shaped authorization header passed" || ok "a HAR-shaped authorization header is refused"
mkdir "$tmp/har2" && echo '{"headers":[{"name":"X-Api-Key","value":"abc"}]}' > "$tmp/har2/a.network"
guard "$tmp/har2" && bad "a HAR-shaped x-api-key header passed" || ok "a HAR-shaped x-api-key header is refused"
# The HTML report keeps its data as a base64 zip inside index.html.
mkdir "$tmp/rep" "$tmp/repsrc" && echo "token $key" > "$tmp/repsrc/report.json" && (cd "$tmp/repsrc" && zip -q ../r.zip report.json)
printf '<html><script id="playwrightReportBase64" type="application/zip">data:application/zip;base64,%s</script></html>\n' "$(base64 < "$tmp/r.zip" | tr -d '\n')" > "$tmp/rep/index.html"
guard "$tmp/rep" && bad "a key inside the HTML report's embedded zip passed" || ok "a key inside the HTML report's embedded zip is refused"
mkdir "$tmp/hdr2" && echo 'x-api-key: abc' > "$tmp/hdr2/a.txt"
guard "$tmp/hdr2" && bad "an x-api-key header passed" || ok "an x-api-key header is refused"
guard "$tmp/missing" && ok "a missing directory is not an error" || bad "a missing directory failed the guard"

# A stack that does not come up must leave its logs (the project is removed right after).
shim=$tmp/shim; mkdir "$shim"
cat > "$shim/docker" <<'EOS'
#!/bin/sh
echo "$*" >> "$SHIM_LOG"
case "$*" in
  *" up "*) echo "boom" >&2; exit 1 ;;
  *" logs "*) echo "SERVER-LOG-MARKER" ;;
esac
exit 0
EOS
chmod +x "$shim/docker"
out=$(PATH="$shim:$PATH" SHIM_LOG="$tmp/shim.log" E2E_FRONTEND_PORT=28981 E2E_SERVER_PORT=28980 E2E_POSTGRES_PORT=25982 E2E_MOCK_PORT=29980 ENV_FILE=/dev/null sh scripts/e2e-browser.sh 2>&1); code=$?
[ "$code" != 0 ] && ok "a stack that fails to start fails the script" || bad "a failing start exited 0"
case "$out" in *SERVER-LOG-MARKER*) ok "a stack that fails to start prints its logs" ;; *) bad "no compose logs after a failed start: $out" ;; esac
l=$(grep -n ' logs ' "$tmp/shim.log" | head -1 | cut -d: -f1); d=$(grep -n ' down ' "$tmp/shim.log" | tail -1 | cut -d: -f1)
{ [ -n "$l" ] && [ -n "$d" ] && [ "$l" -lt "$d" ]; } && ok "the logs are read before the project is removed" || bad "logs not before the final down (logs line '$l', down line '$d')"

[ "$fail" = 0 ] && echo "all e2e-browser safety checks passed"
exit $fail
