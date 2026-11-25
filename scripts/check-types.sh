#!/usr/bin/env bash
# Fail when the generated TypeScript API types no longer match the Go structs.
# The files are regenerated in place, so a failing run leaves them current.
set -euo pipefail
cd "$(dirname "$0")/.."

sum() { cat web/src/api/*.gen.ts | shasum; }

before="$(sum)"
go tool tygo generate
if [ "$(sum)" != "$before" ]; then
  echo "web/src/api/*.gen.ts were stale and have been regenerated: review and commit them" >&2
  exit 1
fi
