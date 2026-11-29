#!/bin/bash
REPO=$(cd "$(dirname "$0")/.." && pwd)
# Apply export-name renaming to all decompiled modules that have sidecars.
set -u
command -v go >/dev/null || { echo "needs go on PATH (https://go.dev/dl)" >&2; exit 1; }
cd "$REPO/data/dongles/station/src"
REN=$(mktemp -d)/re_ghidra_rename$(go env GOEXE); go build -C "$REPO" -o "$REN" ./cmd/re_ghidra_rename
for m in ACJV ACCORE ACRAM ACMEM ACMEME ACSRAM ACTIMER ACUART ACFLASH ACFPGALD ACJVLD; do
  if [ -f "$m.c" ] && [ -f "$m.c.fptrs" ]; then
    "$REN" /dev/null "$m.c" < "$m.c" > "$m.renamed.c" 2>/dev/null
    left=$(grep -c 'FUN_' "$m.renamed.c")
    echo "$m: $left FUN_ remaining"
  fi
done
