#!/usr/bin/env bash
# repack_pom.sh — one-shot: inject an edited POM texture into a PS2 HDD image.
#
#   scripts/repack_pom.sh <target-img> <pom-number> [dry]
#
# Reads your edit from data/converted/gfx/pom/idxpng/<N>.idx.png and the stock texture
# from data/extracted/gfx/pom/<N>.pom (our own extraction), then: encode_pom -> LZSS pack -> locate the block in
# data/extracted/fs/file.bin (by content) -> inject into <target-img>.
#
# The inject is IN-PLACE. To keep the original safe, copy it first and target the
# copy:   cp idm1.img idm1_mod.img   (then run against idm1_mod.img)
# inject_hdd verifies the stock block is present before writing and backs it up,
# so it refuses to clobber the wrong bytes or double-inject. Pass 'dry' to preview
# (locate + map only, no write). Run from the repo root. Override go with GO=...
set -euo pipefail

IMG="${1:?usage: repack_pom.sh <target-img> <pom-number> [dry]}"
N="${2:?need pom number, e.g. 0487}"
DRY="${3:-}"
GO="${GO:-go}"
command -v "$GO" >/dev/null || { echo "needs go on PATH (https://go.dev/dl), or set GO" >&2; exit 1; }

ORIGPOM="data/extracted/gfx/pom/${N}.pom"
IDXPNG="data/converted/gfx/pom/idxpng/${N}.idx.png"
FILEBIN="data/extracted/fs/file.bin"
[ -f "$ORIGPOM" ] || { echo "missing $ORIGPOM" >&2; exit 1; }
[ -f "$IDXPNG"  ] || { echo "missing $IDXPNG (edit it first)" >&2; exit 1; }
[ -f "$FILEBIN" ] || { echo "missing $FILEBIN" >&2; exit 1; }
[ -f "$IMG"     ] || { echo "missing target image $IMG" >&2; exit 1; }

TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT

echo "[1/4] encode_pom: apply edit -> POM"
$GO run ./cmd/encode_pom "$ORIGPOM" "$IDXPNG" "$TMP/new.pom"

echo "[2/4] LZSS pack -> DFS block"
$GO run ./cmd/encode_dfs pack "$TMP/new.pom" "$TMP/new.dfs"

echo "[3/4] locate block in file.bin (by content)"
read -r OFF BS < <($GO run ./cmd/encode_dfs locate "$FILEBIN" "$ORIGPOM" "$TMP/orig.dfs")
echo "      -> file.bin 0x${OFF}, stock blockSize 0x${BS}"

if [ "$DRY" = "dry" ]; then
  echo "[4/4] DRY RUN — map only (no write):"
  $GO run ./cmd/inject_hdd -img "$IMG" map "$OFF"
  echo "dry run complete; nothing written."
  exit 0
fi

echo "[4/4] inject into $IMG"
$GO run ./cmd/inject_hdd -img "$IMG" inject "$OFF" "$TMP/orig.dfs" "$TMP/new.dfs"
echo "done: ${N} repacked into $IMG"
