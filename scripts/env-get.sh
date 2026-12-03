#!/bin/sh
# Usage: env-get.sh NAME DEFAULT
# Prints NAME from the environment, else from .env (the file docker compose
# reads; ENV_FILE overrides the path), else DEFAULT. Only used for ports and the
# dev database credentials, so make and the scripts agree with compose.
name=$1
default=$2
eval "value=\${$name:-}"
file=${ENV_FILE:-$(dirname "$0")/../.env}
if [ -z "$value" ] && [ -f "$file" ]; then
  value=$(sed -n "s/^$name=//p" "$file" | tail -1 | sed 's/[[:space:]]#.*//; s/[[:space:]]*$//' | tr -d "\"'\r")
fi
printf '%s\n' "${value:-$default}"
