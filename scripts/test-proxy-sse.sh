#!/bin/sh
# Proves that the frontend's nginx passes Server-Sent Events through unbuffered.
# It runs the real frontend image in front of a fake upstream that sends one
# event, waits 3 seconds, then sends another: with buffering the client would
# see both at once. Needs docker. MUTATE=gzip|timeout|buffering changes the
# nginx config. Only timeout makes this test FAIL: nginx 1.27 forwards a plain
# chunked stream promptly even with proxy_buffering on or gzip on, so those two
# survive. proxy_buffering off and gzip off stay in the config as explicit
# guarantees; this test does not prove them (ADR-0008).
set -eu
cd "$(dirname "$0")/.."

IMG=composer-frontend-proxytest
NET=composer-proxytest-net
UP=composer-proxytest-upstream
FE=composer-proxytest-frontend
SQUAT=composer-proxytest-squatter
PORT=${PROXYTEST_PORT:-18081}
WORK=""

cleanup() {
  docker rm -f "$UP" "$FE" "$SQUAT" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  [ -z "$WORK" ] || rm -rf "$WORK"
}
trap cleanup EXIT
cleanup
WORK=$(mktemp -d)
fail() { echo "FAIL: $1" >&2; exit 1; }

docker build -q -t "$IMG" frontend >/dev/null
docker network create "$NET" >/dev/null

cat > "$WORK/upstream.js" <<'JS'
const http = require('http')
http.createServer((req, res) => {
  const sse = () => res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' })
  if (req.url === '/healthz') { res.writeHead(200, { 'Content-Type': 'application/json' }); return res.end('{"status":"ok"}') }
  if (req.url === '/slow') {
    // Headers first, events later: like the real server, whose events never share a packet with the headers.
    sse(); res.flushHeaders()
    setTimeout(() => res.write('event: a\ndata: 1\n\n'), 200)
    return void setTimeout(() => { res.write('event: b\ndata: 2\n\n'); res.end() }, 3200)
  }
  if (req.url === '/idle') {
    sse(); let n = 0
    const t = setInterval(() => { res.write(': keepalive\n\n'); if (++n === 4) { clearInterval(t); res.write('event: done\ndata: 1\n\n'); res.end() } }, 2000)
    return
  }
  if (req.url === '/len') {
    let n = 0; req.on('data', (c) => (n += c.length)); req.on('end', () => { res.writeHead(200, { 'Content-Type': 'text/plain' }); res.end(String(n)) }); return
  }
  if (req.url.startsWith('/echo/')) { res.writeHead(200, { 'Content-Type': 'text/plain' }); return res.end(req.url) }
  res.writeHead(404); res.end()
}).listen(8080)
JS
start_upstream() {
  docker run -d --name "$UP" --network "$NET" -v "$WORK/upstream.js:/up.js:ro" node:22-alpine node /up.js >/dev/null
}
ip_of() { docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$1"; }
start_upstream

MOUNT=""
case "${MUTATE:-}" in
  "") ;;
  buffering) sed 's/proxy_buffering off;/proxy_buffering on;/' frontend/nginx/default.conf.template > "$WORK/mutated.template" ;;
  timeout) sed 's/proxy_read_timeout 3600s;/proxy_read_timeout 2s;/' frontend/nginx/default.conf.template > "$WORK/mutated.template" ;;
  gzip) sed 's/gzip off;/gzip on; gzip_proxied any; gzip_types text\/event-stream; gzip_min_length 0;/' frontend/nginx/default.conf.template > "$WORK/mutated.template" ;;
  *) fail "unknown MUTATE value" ;;
esac
if [ -n "${MUTATE:-}" ]; then
  cmp -s "$WORK/mutated.template" frontend/nginx/default.conf.template && fail "mutation did not apply"
  MOUNT="-v $WORK/mutated.template:/etc/nginx/templates/default.conf.template:ro"
fi
# shellcheck disable=SC2086
docker run -d --name "$FE" --network "$NET" -e BACKEND_URL="http://$UP:8080" $MOUNT -p "127.0.0.1:$PORT:80" "$IMG" >/dev/null

i=0
until curl -fsS "http://127.0.0.1:$PORT/api/healthz" >/dev/null 2>&1; do
  i=$((i + 1)); [ "$i" -gt 40 ] && fail "frontend did not become ready"; sleep 0.5
done

# 1. The prefix is stripped and the upstream is reached.
[ "$(curl -fsS "http://127.0.0.1:$PORT/api/healthz")" = '{"status":"ok"}' ] || fail "/api/healthz did not reach the upstream"

# 1b. Only the /api prefix is removed: the rest of the path and the query string
# reach the upstream as sent.
got=$(curl -fsS "http://127.0.0.1:$PORT/api/echo/a%20b/c?x=1&y=%2F2")
[ "$got" = "/echo/a%20b/c?x=1&y=%2F2" ] || fail "path or query changed on the way: $got"

# 2. The first event arrives before the second is even sent.
curl -sN --compressed "http://127.0.0.1:$PORT/api/slow" | while IFS= read -r line; do
  case "$line" in event:*) echo "$(date +%s) $line" ;; esac
done > "$WORK/times"
ta=$(grep 'event: a' "$WORK/times" | cut -d' ' -f1)
tb=$(grep 'event: b' "$WORK/times" | cut -d' ' -f1)
[ -n "$ta" ] && [ -n "$tb" ] || fail "both events were not received"
gap=$((tb - ta))
echo "event a -> b arrival gap: ${gap}s (upstream waits 3s)"
[ "$gap" -ge 2 ] || fail "SSE is buffered: events a and b arrived together (gap ${gap}s)"

# 3. A quiet stream with only keep-alive comments is not cut and ends with its last event.
curl -sN --compressed --max-time 30 "http://127.0.0.1:$PORT/api/idle" | grep -q 'event: done' || fail "idle stream was cut"

# 4. The proxy's body limit is not below the backend's (64 KiB), and is a limit.
head -c 65536 /dev/zero > "$WORK/b64k"
head -c 300000 /dev/zero > "$WORK/b300k"
n=$(curl -fsS -X POST --data-binary "@$WORK/b64k" "http://127.0.0.1:$PORT/api/len")
[ "$n" = "65536" ] || fail "a 64 KiB body did not pass through intact (got $n)"
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST --data-binary "@$WORK/b300k" "http://127.0.0.1:$PORT/api/len")
[ "$code" = "413" ] || fail "an oversize body was not refused with 413 (got $code)"

# 5. Security headers and the SPA fallback.
hdr=$(curl -sI "http://127.0.0.1:$PORT/")
echo "$hdr" | grep -qi "content-security-policy: default-src 'self'" || fail "no Content-Security-Policy"
echo "$hdr" | grep -qi 'x-content-type-options: nosniff' || fail "no X-Content-Type-Options"
curl -fsS "http://127.0.0.1:$PORT/c/some-campaign-id" | grep -q '<div id="app">' || fail "client route did not fall back to index.html"

# 5b. A missing asset is a 404, never the app as 200 text/html (a stale cached
# index.html after a rebuild would otherwise show a blank page), and the page
# itself must not be cached.
code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/assets/does-not-exist.js")
[ "$code" = "404" ] || fail "a missing asset answered $code instead of 404"
for path in / /c/some-campaign-id; do
  h=$(curl -sI "http://127.0.0.1:$PORT$path")
  echo "$h" | grep -qi 'cache-control: no-cache' || fail "$path is cacheable"
  echo "$h" | grep -qi "content-security-policy: default-src 'self'" || fail "$path lost its security headers"
  echo "$h" | grep -qi 'x-content-type-options: nosniff' || fail "$path lost nosniff"
done

# 6. The long read timeout is really configured.
docker exec "$FE" nginx -T 2>/dev/null | grep -q 'proxy_read_timeout 3600s' || fail "proxy_read_timeout is not 3600s"

# 7. The backend is recreated with another address (docker compose up after a
# config change): the proxy finds it again without a frontend restart. The
# squatter takes the old address so the new one must differ.
old_ip=$(ip_of "$UP")
docker rm -f "$UP" >/dev/null
docker run -d --name "$SQUAT" --network "$NET" node:22-alpine sleep 120 >/dev/null
start_upstream
new_ip=$(ip_of "$UP")
[ "$old_ip" != "$new_ip" ] || fail "test setup: the upstream kept its address $old_ip"
i=0
until [ "$(curl -s -m 5 "http://127.0.0.1:$PORT/api/healthz")" = '{"status":"ok"}' ]; do
  i=$((i + 1)); [ "$i" -gt 30 ] && fail "after the backend moved ($old_ip -> $new_ip) the proxy still answers $(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/api/healthz")"; sleep 1
done
echo "backend moved $old_ip -> $new_ip: proxy followed after about ${i}s"

echo "OK: proxy test passed"
