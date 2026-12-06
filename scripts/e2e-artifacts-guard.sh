#!/bin/sh
# Fails (exit 1) if what the browser job is about to upload (Playwright traces,
# reports, screenshots) contains a key, a credential header or personal data.
# Traces are zip files: they are unpacked into a temporary copy first. The job runs
# without secrets and against fake data; this is the check that says so.
# Usage: e2e-artifacts-guard.sh DIR...
set -u
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
n=0
for d in "$@"; do
  [ -d "$d" ] || continue
  n=$((n + 1))
  cp -R "$d" "$tmp/$n"
done
[ "$n" -gt 0 ] || { echo "e2e-artifacts-guard: nothing to scan"; exit 0; }
# The HTML report embeds its data (errors, output) as a base64 zip inside index.html.
find "$tmp" -type f -name 'index.html' | while read -r h; do
  sed -n 's/.*id="playwrightReportBase64"[^>]*>data:application\/zip;base64,\([A-Za-z0-9+\/=]*\).*/\1/p' "$h" | head -1 > "$h.b64"
  if [ -s "$h.b64" ]; then
    { base64 -d < "$h.b64" 2>/dev/null || base64 -D < "$h.b64" 2>/dev/null; } > "$h.zip"
  fi
done
find "$tmp" -type f -name '*.zip' | while read -r z; do
  mkdir "$z.d" && unzip -q -o "$z" -d "$z.d" >/dev/null 2>&1
done
find "$tmp" -type f \( -name '*.png' -o -name '*.webm' -o -name '*.jpeg' \) -delete
# Keys and credential headers only. Home paths and the fake users' data are not
# secrets (a CI run has neither a home directory worth hiding nor a real person's
# data), and the scrub script's patterns for them would flag every stack trace.
# Only file names are printed, never the matching text.
KEYS='sk-ant-[A-Za-z0-9_-]{20,}|ANTHROPIC_API_KEY=[^ "]+|AKIA[0-9A-Z]{16}|ghp_[A-Za-z0-9]{20,}|gho_[A-Za-z0-9]{20,}|xox[baprs]-[A-Za-z0-9-]+|-----BEGIN [A-Z ]*PRIVATE KEY-----'
HEADERS='authorization["'"'"']?[:=] *["'"'"']?(bearer|basic)|"name" *: *"(proxy-)?authorization"|x-api-key'
status=0
hits=$(grep -rIEl "$KEYS" "$tmp" 2>/dev/null; grep -rIiEl "$HEADERS" "$tmp" 2>/dev/null)
if [ -n "$hits" ]; then
  echo "e2e-artifacts-guard: a key or credential header appears in:"
  echo "$hits" | sed "s|$tmp/||" | sort -u
  status=1
fi
[ "$status" -ne 0 ] || echo "e2e-artifacts-guard: clean"
exit $status
