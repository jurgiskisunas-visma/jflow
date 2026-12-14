#!/bin/sh
set -eu

go=$(command -v go || true)
if [ -z "$go" ] && [ -x "$HOME/.claude/tools/go/bin/go" ]; then go="$HOME/.claude/tools/go/bin/go"; fi
if [ -z "$go" ]; then echo "mayor.sh: Go is missing; put go on PATH or install it under ~/.claude/tools/go" >&2; exit 1; fi

temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT
"$go" build -C "$(dirname "$0")/jplan" -ldflags "-s -w" -o "$temp/jmayor" .
"$temp/jmayor" setup "$@"
