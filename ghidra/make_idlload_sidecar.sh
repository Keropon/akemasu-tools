#!/bin/bash
REPO=$(cd "$(dirname "$0")/.." && pwd)
# Build IDLLOAD.c.fptrs sidecar from IDLLOAD.syms.csv (addr,size,name),
# so re_ghidra_rename can name the decompiled functions.
set -u
CSV="$REPO/data/dongles/station/fs/IDLLOAD.syms.csv"
OUT="$REPO/data/dongles/station/src/IDLLOAD.c.fptrs"
[ -f "$CSV" ] || { echo "missing $CSV: make it with cmd/re_elf_symbols" >&2; exit 1; }
mkdir -p "$(dirname "$OUT")"
awk -F, 'NR>1 {n=$3; sub(/^[TDR] /,"",n); printf "%s %s\n", $1, n}' "$CSV" > "$OUT"
echo "wrote $(wc -l < "$OUT") symbols to $OUT"
