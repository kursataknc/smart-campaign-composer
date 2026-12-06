#!/bin/sh
# API-level end-to-end smoke test through the frontend's proxy, against the
# running stack (make up, or docker compose up -d --build). It walks the same
# requests the browser makes: brief -> stream -> edit -> stale approve -> approve
# -> live events until completed -> list, failed view, resend rounds. Uses only curl, sed, grep and awk.
#
# The resend gate (round, confirmation, limit) needs failed messages, and the
# stack's mock provider rarely fails one. An assertion the stack cannot reach is
# printed as "SKIPPED: <why>", never silently passed; the Go tests are the real
# proof. To reach all of them, start the stack with heavy faults, e.g.
#   MOCK_SERVER_ERROR_RATE=0.9 MOCK_DELAY_RATE=0.01 MOCK_DELAY_MS=11000 make up
# (9 in 10 attempts answer 5xx, so most messages fail every round; 1 in 100 is
# slower than SEND_TIMEOUT_SECONDS=10, which makes some failures ambiguous).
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
ok

# The page's own numbers sit before its message list; the list also has an
# "ambiguous" key per message, which num would otherwise pick.
page_num() { sed 's/"messages":.*$//' "$WORK/f.json" | num "$1"; }
read_failed() {
  code=$(curl -s -o "$WORK/f.json" -w '%{http_code}' "$API/campaigns/$ID/messages/failed")
  [ "$code" = "200" ] || fail "failed view: expected 200, got $code"
  FAILED=$(page_num total); AMBIG=$(page_num ambiguous); ROUND=$(page_num retry_round); MAXR=$(page_num max_retry_rounds)
  [ -n "$FAILED" ] && [ -n "$AMBIG" ] && [ -n "$ROUND" ] && [ -n "$MAXR" ] || fail "the failed view lacks total, ambiguous, retry_round or max_retry_rounds: $(head -c 200 "$WORK/f.json")"
}
resend() { # round confirm -> HTTP status in $code, body in r.json
  code=$(curl -s -o "$WORK/r.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data "$1" "$API/campaigns/$ID/retry-failed")
}
expect_code() { # status error-code
  [ "$code" = "$1" ] && grep -q "\"code\":\"$2\"" "$WORK/r.json" || fail "expected $1 $2, got $code: $(head -c 200 "$WORK/r.json")"
}
wait_completed() {
  curl -sN --max-time 150 "$API/campaigns/$ID/events" > "$WORK/events2.txt" || true
  grep '^data:' "$WORK/events2.txt" | tail -1 | grep -q '"status":"completed"' || fail "not completed again after the resend"
}

read_failed
echo "note: $FAILED failed, $AMBIG possibly delivered, round $ROUND of $MAXR"

step="a resend without a round is refused"
resend '{}'; expect_code 400 invalid_request
resend '{"confirm_ambiguous":true}'; expect_code 400 invalid_request
ok

step="a resend naming another round is refused (old tab)"
BEFORE=$FAILED; BEFORE_ROUND=$ROUND
resend "{\"round\":$((ROUND + 1)),\"confirm_ambiguous\":true}"; expect_code 409 retry_round_stale
read_failed
[ "$FAILED" = "$BEFORE" ] && [ "$ROUND" = "$BEFORE_ROUND" ] || fail "a refused resend changed the campaign"
ok

# Rounds: each resend names the round it read; with messages that may have been
# delivered it must also confirm. Stop when nothing failed any more.
GATE_SEEN=0
LIMIT_SEEN=0
while :; do
  read_failed
  if [ "$FAILED" = "0" ]; then
    echo "SKIPPED: resend round $ROUND: no failed messages left, so there is nothing to resend (the stack's mock provider rarely fails; see the header of this script for fault settings)"
    break
  fi
  if [ "$ROUND" -ge "$MAXR" ]; then
    step="the fourth round is refused: all $MAXR rounds are used"
    resend "{\"round\":$ROUND,\"confirm_ambiguous\":true}"; expect_code 409 retry_limit_reached
    BEFORE=$FAILED
    read_failed
    [ "$FAILED" = "$BEFORE" ] || fail "a refused resend changed the failed count"
    ok
    LIMIT_SEEN=1
    break
  fi
  CONFIRM=false
  if [ "$AMBIG" -gt 0 ]; then
    step="round $ROUND: without confirmation the resend is refused and nothing is queued"
    resend "{\"round\":$ROUND}"; expect_code 409 retry_confirmation_required
    BEFORE=$FAILED
    read_failed
    [ "$FAILED" = "$BEFORE" ] || fail "a refused resend changed the failed count ($BEFORE -> $FAILED)"
    ok
    CONFIRM=true
    GATE_SEEN=1
  fi
  step="round $ROUND: resend the failed messages (there were $FAILED)"
  BEFORE=$FAILED
  resend "{\"round\":$ROUND,\"confirm_ambiguous\":$CONFIRM}"
  [ "$code" = "200" ] || fail "expected 200, got $code: $(head -c 300 "$WORK/r.json")"
  [ "$(num requeued < "$WORK/r.json")" = "$BEFORE" ] || fail "requeued is not $BEFORE: $(head -c 100 "$WORK/r.json")"
  wait_completed
  ok
done

[ "$GATE_SEEN" = "1" ] || echo "SKIPPED: confirmation gate: no failed message was possibly delivered on this stack, so the 409 retry_confirmation_required path did not run here (Go tests: TestRetryFailed_AmbiguousWithoutConfirmationIsRefusedAndQueuesNothing, TestRetryFailedEndpoint_AmbiguousNeedsConfirmation)"
[ "$LIMIT_SEEN" = "1" ] || echo "SKIPPED: round limit: the failures ran out before round $MAXR, so retry_limit_reached did not run here (Go tests: TestRetryFailed_RoundLimit, TestRetryFailedEndpoint_StaleRoundAndLimit)"

echo "OK: end-to-end smoke test passed (campaign $ID)"
