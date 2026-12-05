#!/bin/sh
# Tests for scripts/scrub-sessions.sh. Exit 0 only if every case behaves as expected.
here=$(cd "$(dirname "$0")" && pwd)
fail=0

check() { # name, expected exit code, file content
  d=$(mktemp -d)
  printf '%s\n' "$3" > "$d/s.md"
  SCRUB_DIR="$d" sh "$here/scrub-sessions.sh" >/dev/null 2>&1
  got=$?
  rm -rf "$d"
  if [ "$got" -ne "$2" ]; then
    echo "FAIL: $1 (want exit $2, got $got)"
    fail=1
  else
    echo "ok:   $1"
  fi
}

# Must be clean (known non-personal text)
check "attribution address is allowed"        0 'Co-Authored-By: Claude <noreply@anthropic.com>'
check "github noreply address is allowed"     0 'a <96392462+someone@users.noreply.github.com>'
check "sk-ant-* as prose is allowed"          0 'scrub script flags sk-ant-* and tokens'
check "masked home path is allowed"           0 'cd /Users/<user>/project'
check "/Users/... as prose is allowed"        0 'flags e-mail and /Users/... paths'

# Must be flagged (real leaks)
check "real-looking anthropic key"            1 'key=sk-ant-api03-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789'
check "real home path"                        1 'cd /Users/jane/project'
check "personal email"                        1 'mail jane@example.com'
check "other anthropic.com mailbox"           1 'mail jane@anthropic.com'
check "allowed and real email on same line"   1 'noreply@anthropic.com and jane@example.com'

# Anthropic response ids name a request and the account that made it.
check "anthropic workspace id"               1 '(Workspace-ID: wrkspc_01AbCdEfGhIjKlMnOpQrStUv)'
check "anthropic request id"                 1 '(Request-ID: req_011AbCdEfGhIjKlMnOpQrStU)'
check "request_id in json"                   1 '{"request_id":"req_011AbCdEfGhIjKlMnOpQrStU"}'
check "wrkspc_ and req_ as prose is allowed" 0 'the scan flags wrkspc_ and req_ ids'
check "an identifier starting req_ is allowed" 0 'req_id := parse(req_body_without_system)'

exit $fail
