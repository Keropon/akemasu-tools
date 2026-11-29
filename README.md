# AKEMASU-tools

A hobby project to take apart THE IDOLM@STER arcade game (Namco, 2005, System 256): get
its files off the hard disk, turn them into formats normal programs can open, and put
edited ones back. Written in Go, one small command per job.

I will be publishing the notes collected along the way of the development of these tools
slowly, as I want them to be good... So there might be some referenced documents that
still aren't in the repo. Sorry for that.

**You need your own dumps.** Nothing from the game is included. The tools expect the
cabinet's HDD image and the files from its security dongle (a PS2 memory card).

## Setup

Go 1.27 or newer is all most tools need.

```
go build ./...
go run ./cmd/<tool> -h       # every tool runs from the repo root
```

Everything the tools read and write lives in `data/` (ignored by git):

| path                              | what                                                        |
| --------------------------------- | ----------------------------------------------------------- |
| `data/hdd/idm1.img`               | the raw HDD image (`chdman extractraw` if you have a CHD)   |
| `data/dongles/station/fs/IDLLOAD` | the game executable, copied off the Station dongle          |
| `data/dongles/tower/fs/`          | the same files from the Tower (CENTER) dongle               |
| `data/dongles/*/src/`             | Ghidra projects and decompiles of each dongle               |
| `data/extracted/`                 | raw files out of the game, named by the game's own file IDs |
| `data/converted/`                 | the same assets as PNG, WAV, OBJ, MP4, …                    |

Some steps need other programs, on your `PATH` (or in `external/`, also ignored, which
akemasu-mods looks in for `ps2vmc-tool`):

| program                                                   | for                                                                         |
| --------------------------------------------------------- | --------------------------------------------------------------------------- |
| [ffmpeg](https://ffmpeg.org/download.html)                | `convert_adx`, and `convert_ipum -mp4/-png`                                 |
| `chdman` (from [MAME](https://www.mamedev.org))           | turning a CHD into `idm1.img`                                               |
| `ps2vmc-tool`                                             | copying files off the dongle images                                         |
| [Ghidra](https://ghidra-sre.org) 12.1 + a JDK 21 or newer | the `ghidra/` scripts                                                       |
| bash                                                      | `scripts/` and `ghidra/`: Linux, or Git Bash on Windows. Untested on macOS. |

Environment variables, all optional except where a script asks for one:

| variable       | used by                                               | default          |
| -------------- | ----------------------------------------------------- | ---------------- |
| `IMAS_OUT`     | where tools write extracted files                     | `data/extracted` |
| `IMAS_CONV`    | where tools write converted files                     | `data/converted` |
| `GHIDRA`       | `ghidra/*.sh` (required)                              | none             |
| `GO`           | `scripts/repack_pom.sh`                               | `go`             |
| `PFS_IMG`      | `go test ./pkg/pfs` on a real HDD image               | test skipped     |
| `AKEMASU_DATA` | only in examples: the folder with your original dumps | none             |

The tools and scripts say what's missing (program, file or variable) when they stop.

## A first run

```
go run ./cmd/extract_hdd get file.bin song.afs voice0.afs voice1.afs   # into data/extracted/fs
go run ./cmd/verify_dumps -dir data/extracted/fs            # which version is this?
go run ./cmd/extract_assets -extract data/extracted         # all 9458 assets in file.bin
go run ./cmd/extract_afs data/extracted/fs/song.afs         # songs as ADX
go run ./cmd/convert_pom data/extracted/gfx/pom             # every texture as PNG
```

[docs/catalog.md](docs/catalog.md) walks through what comes out.

## The tools

Named by what they do: `extract_` pulls files out of the game's containers, `convert_`
turns a game format into a common one, `encode_` goes back the other way, `inject_` writes
into the HDD image, `get_` dumps tables from the executable, and `re_` helps with
disassembly.

**Extract**

| tool             | what                                                                               |
| ---------------- | ---------------------------------------------------------------------------------- |
| `extract_hdd`    | read the HDD image: `parts` (partition table), `ls`, `get` (copy files out)        |
| `extract_assets` | every asset in `file.bin`, typed and decompressed, using the game's own file table |
| `extract_afs`    | unpack the nested CRI AFS archives (songs, voices), keeping their names            |
| `extract_romdir` | list, extract or build ROMDIR images (IOPRP, dongle modules)                       |
| `verify_dumps`   | hash your dumps and match them against known versions                              |

**Convert**

| tool                                   | what                                                                                  |
| -------------------------------------- | ------------------------------------------------------------------------------------- |
| `convert_pom`                          | POM textures → PNG (or indexed PNG, for editing)                                      |
| `convert_pom_stitch`                   | rejoin the 640-wide textures stored as two tiles                                      |
| `convert_bmp`                          | the BMP textures → PNG                                                                |
| `convert_mdl`                          | MDL models → OBJ, or JSON with skeleton and textures                                  |
| `convert_anm`                          | `.anm` skeletal animation → JSON keyframes                                            |
| `convert_act`                          | `.act` choreography segment lists, paired with their animations                       |
| `convert_vab`                          | sound banks → WAV                                                                     |
| `convert_ipum`                         | movies → MP4                                                                          |
| `convert_script`, `convert_script_sup` | commu bytecode → readable dump or TSV                                                 |
| `convert_sram`                         | the SRAM (test-menu settings, bookkeeping) → JSON and back, with the checksum rebuilt |
| `convert_adx`                          | ADX songs and voices → WAV (or MP3 with `-mp3`), through ffmpeg                       |

**Encode and inject**

| tool                    | what                                                                                             |
| ----------------------- | ------------------------------------------------------------------------------------------------ |
| `encode_pom`            | edited indexed PNG → POM                                                                         |
| `encode_dfs`            | LZSS-pack or unpack a texture block; `locate` finds a texture's block in `file.bin`              |
| `encode_anm`            | MMD `.vmd` motion → game `.anm`; `export` writes a game model and its motions as `.pmx` + `.vmd` |
| `encode_script`         | unpack a `.script` to editable text and pack it back                                             |
| `inject_hdd`            | write an edited asset into the HDD image in place, after checking the original is there          |
| `scripts/repack_pom.sh` | edited PNG → POM → LZSS → HDD image in one go                                                    |

**Game tables** (→ `docs/*.csv`)

The tables in `docs/` that other tools read come from these, so they can be rebuilt from
your own dumps.

| tool                  | what                                                                          |
| --------------------- | ----------------------------------------------------------------------------- |
| `get_item_stats`      | costume and accessory stats                                                   |
| `get_ui_names`        | costume and accessory names as the menus show them                            |
| `get_accessory_table` | accessories: shop list joined with their models and textures                  |
| `get_chara_table`     | every idol model with its skeleton, idle, face and costumes (writes two CSVs) |
| `get_model_anims`     | the animations bundled with each model                                        |
| `get_bone_maps`       | how each skeleton maps bone IDs onto its bones                                |
| `get_stage_table`     | stages and their assets (`-tex`: their texture lists)                         |
| `get_pom_dupes`       | textures stored twice under different IDs                                     |
| `get_param_table`     | per-idol parameter bonuses                                                    |
| `get_method_registry` | the executable's method-registration table                                    |
| `get_commu_graph`     | how commu scripts branch and what each choice does                            |

**Reverse engineering**

These help when reading the executable and its I/O driver modules in Ghidra, which
labels every function it can't name `FUN_<address>`.

| tool               | what                                                                                                                                               |
| ------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| `re_elf_symbols`   | recover function names from `IDLLOAD`, whose `.gnu.linkonce.*` section names still carry them; writes an address,size,name CSV to load into Ghidra |
| `re_iop_modinfo`   | read an IOP driver module's name, version and export/import tables (Namco's layout, which standard tools don't read)                               |
| `re_ghidra_rename` | replace the `FUN_…` names in a decompiled IOP module with its real export names, matched by position against the SDK's `exports.tab`               |
| `re_jal_xref`      | find every `jal`/`j` call to an address in `IDLLOAD`, optionally walking up the callers                                                            |
| `re_acc_roll`      | replay the ACC PRESENT random roll against the item tables                                                                                         |

The Ghidra scripts themselves (headless decompiles of both dongles) are in `ghidra/`. They
are bash (Linux, macOS, or Git Bash on Windows) and need `GHIDRA` set to your Ghidra folder.

## Libraries

The format code the tools share can be imported on its own:

| package    | what                                                                                             |
| ---------- | ------------------------------------------------------------------------------------------------ |
| `pkg/pfs`  | PS2 APA partitions and the PFS file system                                                       |
| `pkg/lzss` | the game's LZSS (DFS blocks): decompress, and an optimal compressor                              |
| `pkg/anm`  | ANM skeletal animation, read and write, byte-exact                                               |
| `pkg/out`  | where outputs go (`$IMAS_OUT`, default `data/extracted`; `$IMAS_CONV`, default `data/converted`) |

## Status

Every asset type in `file.bin` is identified, and most decode: textures, models,
skeletal and morph animation, cameras, sound banks, movies, scripts. Textures, animations
and scripts can be edited and put back. A good part of the game logic (commu branching,
items, endings, stages, costumes) is mapped. What's still open is in
[docs/open_questions.md](docs/open_questions.md).

## Thanks

A big thank you to **Minmode** from the _Modding for You!_ Discord server, who wrote the
Noesis plugin `fmt_Idolmaster_mdl.py`. It was the first thing that could open the game's
models, textures and face morphs, and `convert_mdl` and `convert_pom` started out as
ports of it. This project would have taken a lot longer without it.

Not affiliated with Bandai Namco.
