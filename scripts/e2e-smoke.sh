#!/bin/sh
# API-level end-to-end smoke test through the frontend's proxy, against the
# running stack (make up, or docker compose up -d --build). It walks the same
# requests the browser makes: brief -> stream -> edit -> stale approve -> approve
# -> live events until completed -> list, failed view, resend. Uses only curl, sed, grep and awk.
set -eu

PORT=$(sh "$(dirname "$0")/env-get.sh" FRONTEND_PORT 8081)
BASE="http://127.0.0.1:$PORT"
API="$BASE/api"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

step=""
fail() { echo "FAIL [$step]: $1" >&2; exit 1; }
ok() { echo "ok   [$step]"; }
num() { sed -n "s/.*\"$1\":\([0-9]*\).*/\1/p" | head -1; }

curl -fsS --max-time 5 "$BASE/" >/dev/null 2>&1 || { echo "the stack is not reachable on $BASE: start it with 'make up' (or 'docker compose up -d --build')" >&2; exit 2; }

step="serves the app"
curl -fsS "$BASE/" | grep -q '<div id="app">' || fail "index.html has no app root"
ok

step="create campaign"
BRIEF="Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."
code=$(curl -s -o "$WORK/c.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data "{\"brief\":\"$BRIEF\"}" "$API/campaigns")
[ "$code" = "201" ] || fail "expected 201, got $code: $(head -c 300 "$WORK/c.json")"
ID=$(sed -n 's/.*"id":"\([^"]*\)".*/\1/p' "$WORK/c.json" | head -1)
[ -n "$ID" ] || fail "no campaign id"
grep -q '"model":"demo"' "$WORK/c.json" || echo "note: model is not 'demo' (real LLM mode?)"
TOTAL=$(sed -n 's/.*"audience":{[^}]*"total":\([0-9]*\)}.*/\1/p' "$WORK/c.json" | head -1)
[ "${TOTAL:-0}" -gt 0 ] || fail "audience is empty"
ok

step="stream content"
curl -sN -X POST --max-time 90 "$API/campaigns/$ID/content/stream" > "$WORK/stream.txt"
[ "$(grep -c '^event: final' "$WORK/stream.txt")" = "1" ] || fail "expected exactly one final event: $(head -c 300 "$WORK/stream.txt")"
grep -q '^event: error' "$WORK/stream.txt" && fail "stream contained an error event"
REV=$(grep -A1 '^event: final' "$WORK/stream.txt" | grep '^data:' | num revision)
[ -n "$REV" ] || fail "no revision in the final event"
ok

echo "note: $(grep -c '^event: preview' "$WORK/stream.txt") preview events"

# E2E_KEEP_COPY=1 approves the copy the model wrote (a real-model run); by
# default the copy is edited first, which also exercises revisions.
if [ "${E2E_KEEP_COPY:-}" = "1" ]; then
  REV2=$REV
else

step="edit content (new revision)"
code=$(curl -s -o "$WORK/e.json" -w '%{http_code}' -X PUT -H 'Content-Type: application/json' \
  --data '{"sms_body":"Selam {{first_name}}, sepetin seni bekliyor!","email_subject":"Sepetin seni bekliyor","email_body":"Merhaba {{first_name}}, tamamla."}' "$API/campaigns/$ID/content")
[ "$code" = "200" ] || fail "expected 200, got $code"
REV2=$(num revision < "$WORK/e.json")
[ "$REV2" -gt "$REV" ] || fail "revision did not increase ($REV -> $REV2)"
ok

step="approve a stale revision is refused"
code=$(curl -s -o "$WORK/s.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data "{\"revision\":$REV}" "$API/campaigns/$ID/approve")
[ "$code" = "409" ] && grep -q '"code":"content_changed"' "$WORK/s.json" || fail "expected 409 content_changed, got $code"
ok
fi

step="oversize body gets the backend's JSON error, not nginx's HTML"
{ printf '{"brief":"'; head -c 100000 /dev/zero | tr '\0' 'a'; printf '"}'; } > "$WORK/big.txt"
code=$(curl -s -o "$WORK/big.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data-binary "@$WORK/big.txt" "$API/campaigns")
[ "$code" = "413" ] && grep -q '"code":"body_too_large"' "$WORK/big.json" || fail "expected 413 body_too_large JSON, got $code: $(head -c 120 "$WORK/big.json")"
ok

step="approve the current revision"
code=$(curl -s -o "$WORK/a.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data "{\"revision\":$REV2}" "$API/campaigns/$ID/approve")
[ "$code" = "200" ] || fail "expected 200, got $code: $(head -c 300 "$WORK/a.json")"
grep -q '"status":"approved"\|"status":"sending"\|"status":"completed"' "$WORK/a.json" || fail "campaign not approved"
ok

step="approving again is idempotent"
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data "{\"revision\":$REV2}" "$API/campaigns/$ID/approve")
[ "$code" = "200" ] || fail "expected 200, got $code"
ok

step="live events end with completed"
curl -sN --max-time 90 "$API/campaigns/$ID/events" > "$WORK/events.txt" || true
LAST=$(grep '^data:' "$WORK/events.txt" | tail -1)
[ -n "$LAST" ] || fail "no status event received"
echo "$LAST" | grep -q '"status":"completed"' || fail "last status is not completed: $LAST"
T=$(echo "$LAST" | num total)
DONE=$(echo "$LAST" | grep -o '"\(sent\|failed\|skipped\)":[0-9]*' | cut -d: -f2 | awk '{s+=$1} END {print s+0}')
[ "$DONE" = "$T" ] || fail "sent+failed+skipped ($DONE) != total ($T)"
SENT=$(echo "$LAST" | grep -o '"sent":[0-9]*' | cut -d: -f2 | awk '{s+=$1} END {print s+0}')
echo "ok   [completed] total=$T sent=$SENT"

step="the campaign is in the list"
code=$(curl -s -o "$WORK/l.json" -w '%{http_code}' "$API/campaigns?limit=5")
[ "$code" = "200" ] && grep -q "\"id\":\"$ID\"" "$WORK/l.json" || fail "expected 200 with $ID, got $code: $(head -c 300 "$WORK/l.json")"
grep -q '"phone"\|"email":"\|@example' "$WORK/l.json" && fail "the list carries contact data"
ok

step="failed messages are readable without contact data"
code=$(curl -s -o "$WORK/f.json" -w '%{http_code}' "$API/campaigns/$ID/messages/failed")
[ "$code" = "200" ] || fail "expected 200, got $code"
grep -q '"phone"\|"to":\|@example\|last_error' "$WORK/f.json" && fail "contact data or provider text in the failed view"
FAILED=$(num total < "$WORK/f.json")
ok

step="resend the failed messages (there were $FAILED)"
code=$(curl -s -o "$WORK/r.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data '{}' "$API/campaigns/$ID/retry-failed")
[ "$code" = "200" ] || fail "expected 200, got $code: $(head -c 300 "$WORK/r.json")"
[ "$(num requeued < "$WORK/r.json")" = "$FAILED" ] || fail "requeued is not $FAILED: $(head -c 100 "$WORK/r.json")"
curl -sN --max-time 90 "$API/campaigns/$ID/events" > "$WORK/events2.txt" || true
grep '^data:' "$WORK/events2.txt" | tail -1 | grep -q '"status":"completed"' || fail "not completed again after the resend"
ok

echo "OK: end-to-end smoke test passed (campaign $ID)"
