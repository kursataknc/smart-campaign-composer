#!/bin/sh
# Fails (exit 1) if anything in ai-sessions/ looks like a secret or personal data.
# Patterns are intentionally broad; review hits by hand, then redact.
# Add repo-specific personal strings (name, email, home dir) to ai-sessions/.scrub-extra
# (one extended-regex per line, file is gitignored-by-convention: keep it local).

DIR="ai-sessions"
[ -d "$DIR" ] || { echo "no $DIR/ directory"; exit 0; }

PATTERNS='sk-ant-[A-Za-z0-9_-]+|ANTHROPIC_API_KEY=[^ ]+|AKIA[0-9A-Z]{16}|ghp_[A-Za-z0-9]{20,}|gho_[A-Za-z0-9]{20,}|xox[baprs]-[A-Za-z0-9-]+|-----BEGIN [A-Z ]*PRIVATE KEY-----|/Users/[A-Za-z0-9._-]+|[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}'

HITS=$(grep -rEn --exclude='.scrub-extra' "$PATTERNS" "$DIR" 2>/dev/null)
if [ -f "$DIR/.scrub-extra" ]; then
  EXTRA=$(grep -rEnf "$DIR/.scrub-extra" --exclude='.scrub-extra' "$DIR" 2>/dev/null)
  HITS="$HITS
$EXTRA"
fi

HITS=$(printf '%s' "$HITS" | sed '/^$/d')
if [ -n "$HITS" ]; then
  echo "Possible secrets or personal data in $DIR/:"
  printf '%s\n' "$HITS" | cut -c1-200
  exit 1
fi
echo "scrub-sessions: clean"
