// extract_assets — OUR OWN full asset extractor: the game's own file directory (the
// TOC) + our LZSS codec, no external tool needed. The TOC lives in IDLLOAD, the game
// ELF extracted from either dongle (a raw EE RAM dump also works): 9458 entries
// @ EE 0x005D5414, 12 bytes each = {paddedSpan u32, realSize u32, endOffset u32}.
// CUMULATIVE end-offsets: file N spans [c[N-1], c[N]) in file.bin (c[-1]=0), with
// realSize[N] valid bytes. game-id N is the game's own numbering (the number the
// loader uses); assets carry no names, only these offsets/sizes.
//
// On -extract, POM entries (stored as DFS\x01 LZSS blocks) are DECOMPRESSED; every
// other type is stored raw and written verbatim, typed by magic (anm/act/mdl/mif/
// bva/cmsp/ipum/pbav/pom/script). Verified byte-consistent across all binary types
// (only the text/script sub-labels — script-sup/txt — are a judgement call).
//
// Usage:
//
//	go run ./cmd/extract_assets                      # write manifest CSV to stdout
//	go run ./cmd/extract_assets -extract extracted   # extract all assets into category
//	                                         #   dirs: gfx/{pom,mif,bmp,jp2},
//	                                         #   scene/{mdl,anm,act,bva,cmsp},
//	                                         #   audio/vab, video/ipum, script,
//	                                         #   text, misc/bin
//	go run ./cmd/extract_assets -id 9311             # show one entry (+first bytes)
//
// Defaults assume repo layout; override with -ee and -bin.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Keropon/akemasu-tools/pkg/lzss"
)

const (
	tocEE   = 0x005D5414 // EE vaddr of entry[0]
	tocN    = 9458       // entry count (loader bound: id < 0x24F2)
	entSize = 12
	eeHi    = 0x800000 // top of EE RAM; size of the vaddr-indexed image
)

type entry struct{ pad, real, end uint32 }

func has(b []byte, s string) bool { return len(b) >= len(s) && string(b[:len(s)]) == s }

// hasMIF spots a MIF atlas table whether it starts with "MIF " or a "//MIF "
// annotated variant (the magic sits within the first few bytes).
func hasMIF(b []byte) bool {
	n := len(b)
	if n > 8 {
		n = 8
	}
	return bytes.Contains(b[:n], []byte("MIF "))
}

// isBMP: "BM" alone is far too weak a magic to trust, so also require the header's
// bfSize field to agree with the entry's real size (the container pads, so allow the
// stored size to be the smaller of the two).
func isBMP(b []byte, size int) bool {
	if !has(b, "BM") || len(b) < 6 {
		return false
	}
	return int(binary.LittleEndian.Uint32(b[2:])) == size
}

// magicKind maps an UNCOMPRESSED asset's leading bytes (+ its size) to a file
// extension. Sub-splits the 0x80 game-bytecode files: script-sup = the fixed 256KB
// (0x40000) supplementary data blocks, script = ordinary variable-length scripts;
// readable ASCII/Shift-JIS with no magic = txt; the rest = bin.
func magicKind(b []byte, size int) string {
	switch {
	case has(b, "POM\x00"):
		return "pom"
	case hasMIF(b): // "MIF " at start, or after a "//" comment prefix
		return "mif"
	case has(b, "MDL"):
		return "mdl"
	case has(b, "ANM"):
		return "anm"
	case has(b, "ACT"):
		return "act"
	case has(b, "BVA"):
		return "bva"
	case has(b, "CMSP"):
		return "cmsp"
	case has(b, "ipum"):
		return "ipum"
	case has(b, "pBAV"): // "VABp" byte-swapped — PS2 VAB sound bank (docs/vab_format.md)
		return "pbav"
	case isBMP(b, size):
		return "bmp"
	case has(b, "\x00\x00\x00\x0cjP  "): // JPEG 2000 signature box
		return "jp2"
	case len(b) >= 1 && b[0] == 0x80: // 0x80 opcode escape (see PLAN Ph4)
		if size == 0x40000 {
			return "script-sup"
		}
		return "script"
	case looksText(b):
		return "txt"
	default:
		return "bin"
	}
}

// looksText: ≥85% of the first 128 bytes are ASCII printable/whitespace or a
// Shift-JIS lead byte (≥0x81) — enough to tell text (ASCII/日本語) from binary.
func looksText(b []byte) bool {
	n := len(b)
	if n > 128 {
		n = 128
	}
	if n == 0 {
		return false
	}
	p := 0
	for i := 0; i < n; i++ {
		c := b[i]
		if c == 0x0a || c == 0x0d || c == 0x09 || (c >= 0x20 && c < 0x7f) || c >= 0x81 {
			p++
		}
	}
	return p*100/n >= 85
}

// kind is a light type probe from the first 16 bytes (for the manifest): a DFS\x01
// block is a compressed POM (only POMs are compressed in this game); everything
// else is stored raw and identified by its own magic + size.
func kind(head []byte, size int) string {
	if has(head, "DFS\x01") {
		return "pom"
	}
	return magicKind(head, size)
}

// assetData returns the DECOMPRESSED asset bytes + type, from a full TOC slice.
// DFS\x01 entries are LZSS-expanded (docs/pom_notes.md); other types are raw.
func assetData(raw []byte) (string, []byte) {
	if has(raw, "DFS\x01") {
		dec := lzss.Decompress(raw)
		return magicKind(dec, len(dec)), dec
	}
	return magicKind(raw, len(raw)), raw
}

// byID types the handful of entries that carry no magic and no neighbour to identify
// them from — they are simply known. 71 and 74 are the cabinet's card-printer sheets:
// 512x1024 1bpp, LSB-first, 64 B per row (docs/mono_bitmaps.md). A detector for two
// files would be more code than the two files.
var byID = map[int]string{71: "mono", 74: "mono"}

// pairVAB retypes VAB bodies. A body is raw SPU-ADPCM with no magic of its own, so it
// can only be recognised through its header: every "pbav" entry stores the combined
// header+body length at 0x0C, and its body sits at id±1. Exact on all 34 banks — the
// sizes have to add up to the byte, so this is a proof, not a heuristic. Bodies stay
// "bin" (and land in misc/bin) if no header claims them.
func pairVAB(types []string, sizes []int, head func(id int) []byte) {
	for id, t := range types {
		if t != "pbav" {
			continue
		}
		h := head(id)
		if len(h) < 0x10 {
			continue
		}
		fsize := int(binary.LittleEndian.Uint32(h[0x0C:]))
		for _, c := range []int{id - 1, id + 1} {
			if c >= 0 && c < len(types) && types[c] == "bin" && sizes[id]+sizes[c] == fsize {
				types[c] = "vagbody"
				break
			}
		}
	}
}

// catRel maps an asset type to its extraction subdirectory (relative to the root):
// gfx/scene/audio/video/misc are subdir-per-type; script (script+script-sup) and text
// are flat. Categories name a medium, not an asset type: scene/ is everything feeding
// the 3D renderer (geometry, skeletal + vertex animation, choreography, cameras) —
// only mdl is literally a model, so "models" was a misnomer for four of the five.
// gfx/ is the 2D counterpart; ipum is video; pbav is a VAB sound bank, not model data,
// so it lives in audio/ with its body.
func catRel(ext string) string {
	switch ext {
	case "pom", "mif", "bmp", "jp2", "mono":
		return filepath.Join("gfx", ext)
	case "mdl", "anm", "act", "bva", "cmsp":
		return filepath.Join("scene", ext) // 3D scene data: geometry, animation, cameras
	case "pbav", "vagbody":
		return filepath.Join("audio", "vab") // VAB header + its raw SPU-ADPCM body
	case "ipum":
		return filepath.Join("video", ext)
	case "bin":
		return filepath.Join("misc", ext)
	case "script", "script-sup":
		return "script"
	case "txt":
		return "text"
	default:
		return filepath.Join("misc", ext) // unknown types quarantined under misc/
	}
}

// flatten maps an ELF32 LE (the dongle's IDLLOAD) into an image indexed by EE vaddr, so
// the same tocEE address works for the dongle binary and for a raw EE RAM dump
// (already vaddr-indexed, and passed through untouched).
func flatten(b []byte) []byte {
	if len(b) < 0x34 || string(b[:4]) != "\x7fELF" {
		return b
	}
	phoff := int(binary.LittleEndian.Uint32(b[0x1c:]))
	phentsize := int(binary.LittleEndian.Uint16(b[0x2a:]))
	phnum := int(binary.LittleEndian.Uint16(b[0x2c:]))
	img := make([]byte, eeHi)
	for i := 0; i < phnum; i++ {
		p := b[phoff+i*phentsize:]
		if binary.LittleEndian.Uint32(p) != 1 { // PT_LOAD
			continue
		}
		off := int(binary.LittleEndian.Uint32(p[4:]))
		vaddr := int(binary.LittleEndian.Uint32(p[8:]))
		filesz := int(binary.LittleEndian.Uint32(p[16:]))
		if vaddr+filesz > len(img) || off+filesz > len(b) {
			continue
		}
		copy(img[vaddr:], b[off:off+filesz])
	}
	return img
}

func main() {
	ee := flag.String("ee", "data/dongles/station/fs/IDLLOAD", "IDLLOAD from a dongle (ELF), or a raw EE RAM dump")
	bin := flag.String("bin", "data/extracted/fs/file.bin", "the file.bin container")
	extract := flag.String("extract", "", "if set, write sliced files to this dir as <id>.<ext>")
	one := flag.Int("id", -1, "show a single game-id and exit")
	flag.Parse()

	eeData, err := os.ReadFile(*ee)
	must(err)
	eeData = flatten(eeData)
	fb, err := os.Open(*bin)
	must(err)
	defer fb.Close()
	fbSize, _ := fb.Seek(0, os.SEEK_END)

	// read TOC
	toc := make([]entry, tocN)
	for i := 0; i < tocN; i++ {
		o := tocEE + i*entSize
		toc[i] = entry{
			binary.LittleEndian.Uint32(eeData[o:]),
			binary.LittleEndian.Uint32(eeData[o+4:]),
			binary.LittleEndian.Uint32(eeData[o+8:]),
		}
	}

	// start[N] = c[N-1] (cumulative end-offset table), c[-1]=0.
	start := func(id int) int64 {
		if id == 0 {
			return 0
		}
		return int64(toc[id-1].end)
	}
	read := func(off int64, n int) []byte {
		if off < 0 || off >= fbSize {
			return nil
		}
		if int64(n) > fbSize-off {
			n = int(fbSize - off)
		}
		b := make([]byte, n)
		fb.ReadAt(b, off)
		return b
	}

	// warning: self-check the model on a known entry before trusting it.
	if k := kind(read(start(487), 16), int(toc[487].real)); k != "pom" {
		fmt.Fprintf(os.Stderr, "WARN: model check failed — file 487 @0x%X is %q, expected pom\n", start(487), k)
	}

	// Type every entry first: VAB bodies have no magic and can only be identified
	// from a neighbouring header, so typing has to be whole-catalog before ANY output —
	// including -id, which would otherwise report a body as an untyped "bin".
	types := make([]string, tocN)
	sizes := make([]int, tocN)
	for id := 0; id < tocN; id++ {
		s := start(id)
		size := int64(toc[id].real)
		// guard against the anomalous last/terminator entries (c may wrap to 0)
		if size <= 0 || s+size > fbSize {
			continue
		}
		sizes[id] = int(size)
		types[id] = kind(read(s, 16), int(size))
		if t, ok := byID[id]; ok {
			types[id] = t
		}
	}
	pairVAB(types, sizes, func(id int) []byte { return read(start(id), 16) })

	if *one >= 0 {
		id := *one
		s := start(id)
		fmt.Printf("id %d  start=0x%08X  realSize=0x%X  paddedEnd=0x%08X  type=%s  dest=%s\n",
			id, s, toc[id].real, toc[id].end, types[id], filepath.ToSlash(catRel(types[id])))
		fmt.Printf("  first bytes: % x\n", read(s, 16))
		return
	}

	if *extract != "" {
		must(os.MkdirAll(*extract, 0o755))
	}

	fmt.Println("id,start,size,type,dest") // manifest header
	for id := 0; id < tocN; id++ {
		s, size, ext := start(id), int64(sizes[id]), types[id]
		if ext == "" {
			continue
		}
		fmt.Printf("%d,0x%08X,%d,%s,%s\n", id, s, size, ext, filepath.ToSlash(catRel(ext)))
		if *extract != "" {
			// DFS\x01 entries (POMs) are LZSS-decompressed; everything else is raw.
			// Write into per-type category dirs; zero-pad ids to 4 digits.
			realExt, data := assetData(read(s, int(size)))
			if _, known := byID[id]; ext == "vagbody" || known {
				realExt = ext // magic alone cannot type these; the typing pass can
			}
			dir := filepath.Join(*extract, catRel(realExt))
			must(os.MkdirAll(dir, 0o755))
			must(os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d.%s", id, realExt)), data, 0o644))
		}
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
