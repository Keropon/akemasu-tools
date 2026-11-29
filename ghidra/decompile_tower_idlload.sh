#!/bin/bash
# Decompile tower (CENTER) IDLLOAD: base pass + named pass + fptrs sidecar.
set -u
. "$(dirname "$0")/env.sh"
OUT=$REPO/data/dongles/tower/src
ELF=$REPO/data/dongles/tower/fs/IDLLOAD
CSV=$REPO/data/dongles/tower/fs/IDLLOAD.syms.csv
mkdir -p "$OUT" "$OUT/ghidra_proj"

echo "=== base decompile ==="
"$HEADLESS" "$OUT/ghidra_proj" proj_IDLLOAD \
  -import "$ELF" -processor MIPS:LE:64:default -overwrite \
  -analysisTimeoutPerFile 1200 \
  -scriptPath "$REPO/ghidra/scripts" \
  -postScript DecompileAll.java "$OUT/IDLLOAD.c" \
  -deleteProject 2>&1 | grep -E "Decompiled|ERROR|error" | head -5
echo "  -> $(wc -l < "$OUT/IDLLOAD.c" 2>/dev/null) lines"

echo "=== fptrs sidecar ==="
awk -F, 'NR>1 {n=$3; sub(/^[TDR] /,"",n); printf "%s %s\n", $1, n}' "$CSV" > "$OUT/IDLLOAD.c.fptrs"
echo "  -> $(wc -l < "$OUT/IDLLOAD.c.fptrs") symbols"

echo "=== named decompile ==="
"$HEADLESS" "$OUT/ghidra_proj" proj_IDLLOAD_named \
  -import "$ELF" -processor MIPS:LE:64:default -overwrite \
  -analysisTimeoutPerFile 1200 \
  -scriptPath "$REPO/ghidra/scripts" \
  -postScript DecompileAllNamed.java "$OUT/IDLLOAD_named.c" \
  -deleteProject 2>&1 | grep -E "Decompiled|ERROR|error" | head -5
echo "  -> $(wc -l < "$OUT/IDLLOAD_named.c" 2>/dev/null) lines"
echo ALL_DONE