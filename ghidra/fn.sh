#!/bin/bash
# Print one decompiled function from a Ghidra DecompileAll output.
# Usage: fn.sh FUN_00418210 [data/dongles/station/src/IDLLOAD.c]
[ -n "${1:-}" ] || { echo "usage: fn.sh FUN_xxxxxxxx [decompile.c]" >&2; exit 1; }
f="${2:-data/dongles/station/src/IDLLOAD.c}"
[ -f "$f" ] || { echo "missing $f: decompile first (ghidra/ghidra_decompile.sh)" >&2; exit 1; }
awk -v n="$1" '
  /^[a-zA-Z_].* FUN_00[0-9a-f]{6}\(/ { p = index($0, n "(") > 0 }
  p { print }
' "$f"
