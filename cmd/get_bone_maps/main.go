// get_bone_maps — recover the per-skeleton bone-ID maps that the animation system uses.
//
// These maps are in no asset file: they are hardcoded as MIPS immediates inside IDLLOAD,
// the EE main executable. A static table of "skeleton setup" function pointers (one per
// skeleton) sits in IDLLOAD's data segment; each routine is a fully unrolled
// `lw v0,0xB0(a0)` + `li rX,<boneID>` + `sb rX,<boneIdx>(v0)` sequence that stamps the map
// into the runtime model instance. See docs/bone_id_map.md.
//
// Absolute addresses move between game revisions, so the table is located by signature
// rather than hardcoded.
//
// Takes either an ELF IDLLOAD (mapped to its vaddrs here) or a raw EE RAM dump.
//
// Usage:
//
//	go run ./cmd/get_bone_maps [IDLLOAD]               # all skeletons, CSV (default data/dongles/station/fs/IDLLOAD)
//	go run ./cmd/get_bone_maps [IDLLOAD] 0x2ACDB0  # one routine
package main

import (
	"encoding/binary"
	"fmt"
	"github.com/Keropon/akemasu-tools/internal/cli"
	"log"
	"os"
	"sort"
	"strconv"
)

// Offset of the bone-ID map pointer inside the model_ps2_cube instance. The instance is
// allocated by model_ps2_cube.cpp:661 and the map is zero-filled to 0xFF at construction,
// so bone 0 (the root, never stored) reads back as 0xFF = "no animation channel".
const mapPtrOff = 0xB0

// lw v0,0xB0(a0) — the first thing every setup routine does.
const sigLoad = 0x8C8200B0

const (
	eeLo    = 0x100000 // plausible EE code/data band
	eeHi    = 0x800000
	minRun  = 8  // shortest fn-pointer run we accept as "the table"
	sigScan = 24 // instructions to scan for sigLoad at a candidate entry point
)

func main() {
	cli.Usage(0, "usage: get_bone_maps [IDLLOAD | ee-ram.bin] [routine-addr]\n  default data/dongles/station/fs/IDLLOAD; with an address, only that skeleton routine")
	path := "data/dongles/station/fs/IDLLOAD"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	mem, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	mem = flatten(mem)
	if len(os.Args) > 2 {
		fn, err := strconv.ParseUint(os.Args[2], 0, 32)
		if err != nil {
			log.Fatal(err)
		}
		print1(-1, uint32(fn), mem)
		return
	}
	table, n := findTable(mem)
	if n == 0 {
		fmt.Fprintln(os.Stderr, "no skeleton table found (is the in-game module loaded in this RAM dump?)")
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "skeleton table @ %08X, %d entries\n", table, n)
	fmt.Println("skeleton,setup_fn,bones,map")
	for i := 0; i < n; i++ {
		print1(i, binary.LittleEndian.Uint32(mem[table+i*4:]), mem)
	}
}

// flatten turns an ELF32 LE into an image indexed by vaddr, so the same address arithmetic
// works for IDLLOAD and for a raw EE RAM dump (which is already vaddr-indexed).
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

// findTable returns the longest run of words that point at a skeleton setup routine.
func findTable(mem []byte) (addr, count int) {
	isSetupFn := func(fn uint32) bool {
		if fn < eeLo || int(fn)+sigScan*4 > eeHi {
			return false
		}
		for i := 0; i < sigScan; i++ {
			if binary.LittleEndian.Uint32(mem[int(fn)+i*4:]) == sigLoad {
				return true
			}
		}
		return false
	}
	for a := eeLo; a < eeHi; a += 4 {
		n := 0
		for ; a+n*4 < eeHi && isSetupFn(binary.LittleEndian.Uint32(mem[a+n*4:])); n++ {
		}
		if n > count && n >= minRun {
			addr, count = a, n
		}
		a += n * 4
	}
	return
}

func print1(i int, fn uint32, mem []byte) {
	idx, m := replay(mem, int(fn))
	fmt.Printf("%d,%08X,%d,", i, fn, len(idx))
	for n, k := range idx {
		if n > 0 {
			fmt.Print(" ")
		}
		fmt.Printf("%d:%02X", k, m[k])
	}
	fmt.Println()
}

// replay interprets the unrolled store sequence. Only the handful of opcodes these
// generated routines use are modelled; anything else is skipped.
func replay(b []byte, pc int) ([]int, map[int]byte) {
	var r [32]uint32
	out := map[int]byte{}
	base := -1
	for i := 0; i < 4000 && pc+i*4+4 <= len(b); i++ {
		w := binary.LittleEndian.Uint32(b[pc+i*4:])
		op, rs, rt := w>>26, int((w>>21)&31), int((w>>16)&31)
		imm := uint16(w)
		switch {
		case (op == 8 || op == 9) && rs == 0: // addiu rt,zero,imm  (li)
			r[rt] = uint32(imm)
		case op == 0x23 && imm == mapPtrOff: // lw rt,0xB0(a0)
			base = rt
		case op == 0x28 && base >= 0 && rs == base: // sb rt,off(base)
			out[int(int16(imm))] = byte(r[rt])
		case op == 0 && w&0x3f == 8: // jr ra
			i = 4000
		}
	}
	keys := make([]int, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	return keys, out
}
