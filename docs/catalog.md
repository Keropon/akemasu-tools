# What's on the disk

A tour of THE IDOLM@STER arcade HDD (`idm1.img`) and where every kind of asset ends up
once extracted. Disk layout details are in [pfs_format.md](pfs_format.md), the asset
directory in [file_directory.md](file_directory.md).

## The game partition

The HDD is a PS2 APA disk. The game lives on the `IDOLMAIN` PFS partition, in a single
folder:

| file | size | what |
|------|------|------|
| `file.bin` | 1234 MB | every asset except audio, two `IDM0-A` archives back to back |
| `song.afs` | 880 MB | songs (nested CRI AFS) |
| `voice0.afs` | 2020 MB | voice lines (nested CRI AFS) |
| `voice1.afs` | 1654 MB | voice lines (nested CRI AFS) |
| `0flist.dir` | 0 | empty |

```
go run ./cmd/extract_hdd ls              # list them
go run ./cmd/extract_hdd get file.bin song.afs voice0.afs voice1.afs   # copy them to data/extracted/fs/
```

## file.bin

`file.bin` holds 9458 assets, packed in 0x800-aligned slots. Assets carry no names; the
game finds them through a directory table compiled into its executable (`IDLLOAD`), and
`extract_assets` reads that same table, so every asset comes out under the game's own
file id. Textures are stored LZSS-compressed inside `DFS\x01` blocks (see
[pom_notes.md](pom_notes.md)); everything else is stored as is.

The two archives carry build dates in their text banners: 06/06/2005 and 06/19/2005 (the
second starts at `0x4901D000`).

```
go run ./cmd/extract_assets -extract data/extracted
```

## Extracted (`data/extracted/`)

Raw game bytes, named `NNNN.<ext>` by game file id. `assets_manifest.csv` lists every
asset as `id,start,size,type,dest`.

| path | contents | count | tool |
|------|----------|-------|------|
| `extracted/fs/file.bin`, `extracted/fs/*.afs` | the partition's files | 4 | `extract_hdd` |
| `gfx/pom/` | palettized textures ([pom_notes.md](pom_notes.md)) | 3137 | `extract_assets` |
| `gfx/mif/` | texture-atlas slice tables | 372 | `extract_assets` |
| `gfx/bmp/` | BMP textures (card-printer art, portraits) | 40 | `extract_assets` |
| `gfx/jp2/` | JPEG 2000 portraits, one per idol | 9 | `extract_assets` |
| `gfx/mono/` | 512×1024 1bpp card-printer sheets ([mono_bitmaps.md](mono_bitmaps.md)) | 2 | `extract_assets` |
| `scene/mdl` | models: geometry and skeleton | 1492 | `extract_assets` |
| `scene/anm` | skeletal animations ([anm_format.md](anm_format.md)) | 1471 | `extract_assets` |
| `scene/act` | choreography segment lists | 97 | `extract_assets` |
| `scene/bva` | vertex-morph (face) animations ([bva_format.md](bva_format.md)) | 526 | `extract_assets` |
| `scene/cmsp` | camera tracks ([cmsp_format.md](cmsp_format.md)) | 82 | `extract_assets` |
| `audio/vab/` | PS2 VAB sound banks ([vab_format.md](vab_format.md)) | 34 + 34 | `extract_assets` |
| `script/` | commu scripts, `.script` and `.script-sup` ([script_format.md](script_format.md)) | 858 + 1053 | `extract_assets` |
| `text/` | plain text, ASCII or Shift-JIS | 62 | `extract_assets` |
| `video/ipum/` | PS2 IPU movies ([ipum_format.md](ipum_format.md)) | 43 | `extract_assets` |
| `misc/bin/` | not identified yet ([misc_bin_inventory.md](misc_bin_inventory.md)) | 146 | `extract_assets` |
| `audio/{song,voice0,voice1}/` | CRI ADX, named folders + `*_manifest.csv` | 25,351 | `extract_afs` |

All ADX files are 48 kHz:

| archive | ADX files | size |
|---------|-----------|------|
| song | 592 | 879 MB |
| voice0 | 13,183 | 2006 MB |
| voice1 | 11,576 | 1641 MB |
| **total** | **25,351** | **4.5 GB** |

## Converted (`data/converted/`)

Everything derived, laid out as `{type}/{format}/`. Formats that are already easy to open
(BMP, JP2) are left alone.

| path | contents | count | tool |
|------|----------|-------|------|
| `gfx/pom/png/` | every POM as PNG, one per palette | 16,846 | `convert_pom` |
| `gfx/pom/idxpng/` | indexed PNG + `.gpl` palette, for editing and repacking | 3137 | `convert_pom -indexed` |
| `gfx/pom/stitched/` | 640-wide textures stored as two tiles, rejoined | 191 | `convert_pom_stitch` |
| `gfx/gsvram/png/` | textures read out of GS memory in savestates | 28 | `convert_gs_vram`, `convert_gs_texture` (removed; initial commit 6f2df56) |
| `audio/wav/{song,voice0,voice1}/` | ADX → 16-bit PCM WAV | 25,351 | `convert_adx` |
| `audio/mp3/song/` | songs as MP3 | 592 | `convert_adx -mp3` |
| `audio/wav/sfx/<bank>/` | sound-bank samples → WAV | 191 | `convert_vab` |
| `audio/vab/` | each VAB split into `.vh` + `.vb`, the halves PS2 tools expect | 34 + 34 | `convert_vab` |
| `video/mp4/` | movies → H.264 | 43 | `convert_ipum` |
| `video/ipu/` | movies repacked as plain `.ipu` (lossless, ffmpeg plays it) | 43 | `convert_ipum` |
| `scene/obj/` | models → OBJ | — | `convert_mdl` |

ADX is lossy ADPCM that decodes to 16-bit samples, so 16-bit WAV is an exact copy of what
the game plays. Expect about 3.5× the size (4.5 GB of ADX → ~16 GB of WAV).
