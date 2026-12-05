#!/bin/sh
# Fails (exit 1) if anything in ai-sessions/ looks like a secret or personal data.
# Patterns are intentionally broad; review hits by hand, then redact.
# Known non-personal tokens are stripped before matching (see ALLOW below).
# Add repo-specific personal strings (name, project names, home dir) to ai-sessions/.scrub-extra
# (one extended-regex per line; keep that file local, it is not meant to be shared).
# SCRUB_DIR overrides the scanned directory (used by scripts/test-scrub.sh).

DIR="${SCRUB_DIR:-ai-sessions}"
[ -d "$DIR" ] || { echo "no $DIR/ directory"; exit 0; }

# Workspace and request ids (wrkspc_..., req_...) identify the account and its calls; API
# error text carries them.
# Real Anthropic keys are sk-ant- followed by 20+ key characters; the bare prefix in prose is fine.
PATTERNS='sk-ant-[A-Za-z0-9_-]{20,}|(wrkspc|req)_[0-9][A-Za-z0-9]{15,}|ANTHROPIC_API_KEY=[^ ]+|AKIA[0-9A-Z]{16}|ghp_[A-Za-z0-9]{20,}|gho_[A-Za-z0-9]{20,}|xox[baprs]-[A-Za-z0-9-]+|-----BEGIN [A-Z ]*PRIVATE KEY-----|/Users/[A-Za-z0-9][A-Za-z0-9._-]*|[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}'

# Public, non-personal addresses (commit attribution, GitHub noreply). Removed per line, so
# line numbers stay correct and a real address on the same line is still caught.
ALLOW='s/noreply@anthropic\.com//g; s/[A-Za-z0-9._%+-]*@users\.noreply\.github\.com//g'

HITS=""
for f in $(find "$DIR" -type f ! -name '.scrub-extra'); do
  H=$(sed "$ALLOW" "$f" | grep -En "$PATTERNS" | sed "s|^|$f:|")
  [ -n "$H" ] && HITS="$HITS
$H"
  if [ -f "$DIR/.scrub-extra" ]; then
    X=$(grep -Enf "$DIR/.scrub-extra" "$f" | sed "s|^|$f:|")
    [ -n "$X" ] && HITS="$HITS
$X"
  fi
done

HITS=$(printf '%s' "$HITS" | sed '/^$/d')
if [ -n "$HITS" ]; then
  echo "Possible secrets or personal data in $DIR/:"
  printf '%s\n' "$HITS" | cut -c1-200
  exit 1
fi
echo "scrub-sessions: clean"
