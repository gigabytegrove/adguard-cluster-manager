#!/usr/bin/env bash
set -Eeuo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

mkdir -p node_modules/.cache

OUT="$(mktemp -d "$PWD/node_modules/.cache/agcm-unit.XXXXXX")"

trap 'rm -rf -- "$OUT"' EXIT

./node_modules/.bin/tsc \
    --project test/tsconfig.json \
    --outDir "$OUT"

printf '{"type":"module"}\n' > "$OUT/package.json"

node --test "$OUT"/test/*.test.mjs
