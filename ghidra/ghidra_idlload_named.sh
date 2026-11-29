#!/bin/bash
# Decompile IDLLOAD with section-name function creation.
set -u
. "$(dirname "$0")/env.sh"
OUT=$REPO/data/dongles/station/src
mkdir -p "$OUT" "$OUT/ghidra_proj"
"$HEADLESS" "$OUT/ghidra_proj" proj_IDLLOAD_named \
  -import "$REPO/data/dongles/station/fs/IDLLOAD" \
  -processor MIPS:LE:64:default \
  -overwrite \
  -analysisTimeoutPerFile 1200 \
  -scriptPath "$REPO/ghidra/scripts" \
  -postScript DecompileAllNamed.java "$OUT/IDLLOAD_named.c" \
  -deleteProject 2>&1 | grep -E "Created|Decompiled|ERROR" | head -10
echo DONE
