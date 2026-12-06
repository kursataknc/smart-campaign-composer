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

# ---- Scheduled sending (ADR-0012) ------------------------------------------
# Real clock, short delay: the campaign must wait for its time, then go out; a
# second one is cancelled before it starts. Waits are on conditions with a
# deadline, never a fixed sleep.
iso_utc() { date -u -d "@$1" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$1" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || true; }
campaign_status() { curl -s "$API/campaigns/$1" | grep -o '"status":"[a-z]*"' | head -1 | cut -d'"' -f4; }
first_frame() { curl -sN --max-time 3 "$API/campaigns/$1/events" 2>/dev/null | grep -m1 '^data:' || true; }
prepare() { # -> campaign id in $SID, its content revision in $SREV
  code=$(curl -s -o "$WORK/sc.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data "{\"brief\":\"$BRIEF\"}" "$API/campaigns")
  [ "$code" = "201" ] || fail "scheduling: create expected 201, got $code"
  SID=$(sed -n 's/.*"id":"\([^"]*\)".*/\1/p' "$WORK/sc.json" | head -1)
  curl -sN -X POST --max-time 90 "$API/campaigns/$SID/content/stream" > "$WORK/sstream.txt"
  code=$(curl -s -o "$WORK/se.json" -w '%{http_code}' -X PUT -H 'Content-Type: application/json' \
    --data '{"sms_body":"Selam {{first_name}}, sepetin seni bekliyor!","email_subject":"Sepetin seni bekliyor","email_body":"Merhaba {{first_name}}, tamamla."}' "$API/campaigns/$SID/content")
  [ "$code" = "200" ] || fail "scheduling: edit expected 200, got $code"
  SREV=$(num revision < "$WORK/se.json")
}
approve_at() { # campaign revision send_at-json -> status in $code, body in sa.json
  code=$(curl -s -o "$WORK/sa.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data "{\"revision\":$2,\"send_at\":$3}" "$API/campaigns/$1/approve")
}
post_cancel() { code=$(curl -s -o "$WORK/sx.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data '{}' "$API/campaigns/$1/cancel"); }

NOW=$(date +%s)
if [ -z "$(iso_utc "$NOW")" ]; then
  echo "SKIPPED: scheduled sending: this machine's date(1) can neither format an epoch with -d nor with -r, so no send_at could be computed (Go tests: TestScheduled_*, TestApprove_WithSendAt_*)"
else
  step="scheduling: a malformed or out-of-window send_at is refused and leaves the draft"
  prepare
  approve_at "$SID" "$SREV" '"tomorrow"';                         [ "$code" = "400" ] && grep -q '"code":"send_at_invalid"' "$WORK/sa.json" || fail "expected 400 send_at_invalid, got $code"
  approve_at "$SID" "$SREV" '"2026-12-14T09:00:00"';              [ "$code" = "400" ] && grep -q '"code":"send_at_invalid"' "$WORK/sa.json" || fail "no offset: expected 400 send_at_invalid, got $code"
  approve_at "$SID" "$SREV" "\"$(iso_utc $((NOW - 3600)))\"";     [ "$code" = "422" ] && grep -q '"code":"send_at_in_past"' "$WORK/sa.json" || fail "expected 422 send_at_in_past, got $code"
  approve_at "$SID" "$SREV" "\"$(iso_utc $((NOW + 31 * 86400)))\""; [ "$code" = "422" ] && grep -q '"code":"send_at_too_far"' "$WORK/sa.json" || fail "expected 422 send_at_too_far, got $code"
  [ "$(campaign_status "$SID")" = "draft" ] || fail "a refused approval changed the campaign"
  ok

  step="scheduling: cancel a campaign before its time"
  CANCEL_AT=$(iso_utc $((NOW + 3600)))
  approve_at "$SID" "$SREV" "\"$CANCEL_AT\""
  [ "$code" = "200" ] && grep -q "\"send_at\":\"$CANCEL_AT\"" "$WORK/sa.json" || fail "expected 200 with send_at $CANCEL_AT, got $code: $(head -c 300 "$WORK/sa.json")"
  [ "$(campaign_status "$SID")" = "approved" ] || fail "a scheduled campaign should be approved"
  FRAME=$(first_frame "$SID")
  echo "$FRAME" | grep -q '"sent":0' && ! echo "$FRAME" | grep -q '"queued":0,"sending":0,"sent":0,"failed":0,"skipped":0}' || fail "scheduled campaign has no queued messages: $FRAME"
  post_cancel "$SID"
  [ "$code" = "200" ] && grep -q '"status":"cancelled"' "$WORK/sx.json" && grep -q '"cancelled_at":"' "$WORK/sx.json" || fail "expected 200 cancelled, got $code: $(head -c 300 "$WORK/sx.json")"
  post_cancel "$SID"
  [ "$code" = "200" ] || fail "a second cancel should be 200, got $code"
  FRAME=$(first_frame "$SID")
  echo "$FRAME" | grep -q '"status":"cancelled"' && echo "$FRAME" | grep -q '"sent":0' || fail "cancelled campaign frame: $FRAME"
  echo "$FRAME" | grep -q 'all_recipients_skipped' && fail "a cancel was reported as all recipients skipped"
  code=$(curl -s -o "$WORK/rr.json" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data '{"round":0,"confirm_ambiguous":true}' "$API/campaigns/$SID/retry-failed")
  [ "$code" = "409" ] && grep -q '"code":"invalid_state"' "$WORK/rr.json" || fail "a cancelled campaign must refuse a resend (409 invalid_state), got $code: $(head -c 200 "$WORK/rr.json")"
  ok

  step="scheduling: a campaign waits for its time, then is sent"
  prepare
  SEND_EPOCH=$((NOW + 25))
  SEND_AT=$(iso_utc "$SEND_EPOCH")
  approve_at "$SID" "$SREV" "\"$SEND_AT\""
  [ "$code" = "200" ] && grep -q "\"send_at\":\"$SEND_AT\"" "$WORK/sa.json" || fail "expected 200 with send_at $SEND_AT, got $code: $(head -c 300 "$WORK/sa.json")"
  if [ "$(date +%s)" -ge "$((SEND_EPOCH - 3))" ]; then
    echo "SKIPPED: waiting for the send time: the approval took too long ($(date +%s) vs $SEND_EPOCH), so 'nothing is sent early' could not be observed here (Go tests: TestScheduled_NothingIsSentBeforeItsTime)"
    DEADLINE=$((SEND_EPOCH + 90))
  else
    FRAME=$(first_frame "$SID")
    echo "$FRAME" | grep -q '"status":"approved"' && echo "$FRAME" | grep -q '"sent":0' || fail "before the send time: $FRAME"
    DEADLINE=$((SEND_EPOCH + 90))
  fi
  EARLY=0
  while :; do
    st=$(campaign_status "$SID")
    [ "$st" = "completed" ] && break
    if [ "$(date +%s)" -lt "$((SEND_EPOCH - 1))" ] && [ "$st" != "approved" ]; then EARLY=1; break; fi
    [ "$(date +%s)" -lt "$DEADLINE" ] || fail "the campaign did not complete by the deadline (status $st)"
    sleep 1
  done
  [ "$EARLY" = "0" ] || fail "the campaign started before its send time (status $st)"
  FRAME=$(first_frame "$SID")
  T=$(echo "$FRAME" | num total)
  DONE=$(echo "$FRAME" | grep -o '"\(sent\|failed\|skipped\)":[0-9]*' | cut -d: -f2 | awk '{s+=$1} END {print s+0}')
  [ "$DONE" = "$T" ] && [ "${T:-0}" -gt 0 ] || fail "sent+failed+skipped ($DONE) != total ($T): $FRAME"
  ok

  step="scheduling: a completed campaign can no longer be cancelled"
  post_cancel "$SID"
  [ "$code" = "409" ] && grep -q '"code":"cancel_too_late"' "$WORK/sx.json" || fail "expected 409 cancel_too_late, got $code: $(head -c 200 "$WORK/sx.json")"
  ok
fi

echo "OK: end-to-end smoke test passed (campaign $ID)"
