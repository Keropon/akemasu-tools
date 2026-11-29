#!/bin/bash
# Run Ghidra headless analysis + full decompilation on PS2 modules.
# Usage: ghidra_decompile.sh <output_dir> <file1> [file2 ...]
set -u
. "$(dirname "$0")/env.sh"
OUT="${1:?usage: ghidra_decompile.sh <output_dir> <file1> [file2 ...]}"; shift
[ $# -gt 0 ] || die "usage: ghidra_decompile.sh <output_dir> <file1> [file2 ...]"
PROJ="$OUT/ghidra_proj"
mkdir -p "$OUT" "$PROJ"

for f in "$@"; do
  name=$(basename "$f")
  # Force correct language: IOP modules are MIPS R3000A (32-bit),
  # IDLLOAD is EE R5900 (64-bit). Told apart by the ELF flags.
  lang=MIPS:LE:32:default
  [ "$(od -An -tu1 -j39 -N1 "$f")" -ge 32 ] && lang=MIPS:LE:64:default   # e_flags arch >= mips3
  echo "=== Analyzing $name ($lang) ==="
  "$HEADLESS" "$PROJ" "proj_${name}" \
    -import "$f" \
    -processor "$lang" \
    -overwrite \
    -analysisTimeoutPerFile 900 \
    -scriptPath "$REPO/ghidra/scripts" \
    -postScript DecompileAll.java "$OUT/${name}.c" \
    -deleteProject 2>&1 | grep -E "Decompiled|REPORT: Analysis|ERROR|error" | head -4
  echo "  -> $OUT/${name}.c ($(wc -l < "$OUT/${name}.c" 2>/dev/null) lines)"
done
echo DONE
