#!/bin/sh
# Prints -race when the Go race detector can be built here (it needs cgo and a
# working C compiler). Otherwise prints nothing and warns on stderr, so
# `make test` still runs. REQUIRE_RACE=1 turns that into a failure.
cc=$(go env CC 2>/dev/null)
out=$(mktemp)
if [ "$(go env CGO_ENABLED 2>/dev/null)" = "1" ] &&
  echo 'int main(void){return 0;}' | $cc -x c - -o "$out" >/dev/null 2>&1; then
  rm -f "$out"
  echo "-race"
  exit 0
fi
rm -f "$out"
echo "WARNING: no working C compiler (CC=$cc): running the Go tests WITHOUT -race." >&2
echo "WARNING: install one (Xcode command line tools, or build-essential) to check for data races." >&2
[ "${REQUIRE_RACE:-}" = "1" ] && exit 1
exit 0
