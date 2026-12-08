#!/usr/bin/env bash
# Prints the connector version from the ClientVersion constant in handler/handler.go
# and fails unless it is a single, valid semantic version (without the "v").
set -euo pipefail

cd "$(dirname "$0")/../.."

matches=$(sed -nE 's/^[[:space:]]*ClientVersion[[:space:]]*=[[:space:]]*"([^"]*)".*/\1/p' handler/handler.go)

count=$(printf '%s\n' "$matches" | grep -c . || true)
if [ "$count" -eq 0 ]; then
  echo "no non-empty ClientVersion constant found in handler/handler.go" >&2
  exit 1
elif [ "$count" -gt 1 ]; then
  echo "multiple ClientVersion constants found in handler/handler.go" >&2
  exit 1
fi

number='(0|[1-9][0-9]*)'
identifier="($number|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
version_pattern="^$number\\.$number\\.$number(-$identifier(\\.$identifier)*)?$"
if ! [[ $matches =~ $version_pattern ]]; then
  echo "ClientVersion \"$matches\" is not a semantic version like 1.2.3" >&2
  exit 1
fi

printf '%s\n' "$matches"
