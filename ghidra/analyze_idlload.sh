#!/bin/bash
# Build a persistent Ghidra project for the Station and Tower IDLLOAD so that
# later DecompileList/DisasmList/DecompileRegion passes run with -process -noanalysis (seconds instead of ~30 min).
#
# Usage: ghidra/analyze_idlload.sh [station|tower|both]
set -u
. "$(dirname "$0")/env.sh"
PROJ=$REPO/data/dongles/station/src/ghidra_proj_win
mkdir -p "$PROJ"
which="${1:-both}"
run() { # name elf
  echo "=== analyzing $1 ($2) ==="
  "$HEADLESS" "$PROJ" "$1" \
    -import "$2" -processor MIPS:LE:64:default -overwrite \
    -analysisTimeoutPerFile 2400 \
    -scriptPath "$REPO/ghidra/scripts" 2>&1 | grep -E "REPORT|ERROR|Exception|Import|Analysis succeeded" | head -20
  echo "=== $1 done ==="
}
[ "$which" = station ] || [ "$which" = both ] && run proj_station "$REPO/data/dongles/station/fs/IDLLOAD"
[ "$which" = tower ]   || [ "$which" = both ] && run proj_tower   "$REPO/data/dongles/tower/fs/IDLLOAD"
echo ALL_DONE
