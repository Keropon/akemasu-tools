# Sourced by the other ghidra/*.sh scripts. Needs GHIDRA set to your Ghidra install
# (https://ghidra-sre.org, 12.1) and a JDK 21+, which
# Ghidra finds through JAVA_HOME or PATH.
REPO=$(cd "$(dirname "$0")/.." && pwd)
die() { echo "$*" >&2; exit 1; }
[ -n "${GHIDRA:-}" ] || die "set GHIDRA to your Ghidra install folder (https://ghidra-sre.org)"
HEADLESS=$GHIDRA/support/analyzeHeadless
[ -f "$HEADLESS" ] || HEADLESS=$HEADLESS.bat   # Windows
[ -f "$HEADLESS" ] || die "no support/analyzeHeadless under GHIDRA=$GHIDRA"
