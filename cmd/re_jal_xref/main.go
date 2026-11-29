// re_jal_xref — find jal/j callers of addresses in dongles/station/fs/IDLLOAD's .text.
//
// Written 2026-09-15 after a BE/LE mistake produced a false "0 callers" result:
// IDLLOAD instruction words decode with struct '<I' (little-endian), matching
// `mipsel-none-elf-objdump -d` exactly (bytes d0 ff bd 27 = 0x27bdffd0 =
// addiu sp,sp,-48 at vaddr 0x42491c). Do NOT byteswap.
//
// Usage:
//
//	re_jal_xref -check                 # golden: FUN_00424738 has 8 callers, FUN_00423CF8 3
//	re_jal_xref 0x424738 0x423cf8 ...  # list callers per target
//	re_jal_xref -up 0x423cf8           # walk the caller graph up to 4 levels
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
)

const (
	mapBase = 0x1FF000 // vaddr = file offset + 0x1FF000
	rxLo    = 0x1000   // .text file range
	rxHi    = 0x2AC2E0
)

type sym struct {
	addr, size uint32
	name       string
}

func main() {
	elfPath := flag.String("elf", "data/dongles/station/fs/IDLLOAD", "ELF file")
	symPath := flag.String("syms", "data/dongles/station/fs/IDLLOAD.syms.csv", "addr,size,name CSV")
	up := flag.String("up", "", "walk callers upwards from this address")
	depth := flag.Int("depth", 4, "max levels for -up")
	check := flag.Bool("check", false, "run the golden self-check")
	flag.Parse()

	buf, err := os.ReadFile(*elfPath)
	if err != nil {
		log.Fatal(err)
	}
	var syms []sym
	if b, err := os.ReadFile(*symPath); err == nil {
		rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
		if err != nil {
			log.Fatal(err)
		}
		for _, r := range rows {
			if len(r) < 3 || r[0] == "addr" {
				continue
			}
			a, e1 := strconv.ParseUint(r[0], 16, 32)
			s, e2 := strconv.ParseUint(r[1], 16, 32)
			if e1 == nil && e2 == nil {
				syms = append(syms, sym{uint32(a), uint32(s), r[2][2:]})
			}
		}
		sort.Slice(syms, func(i, j int) bool { return syms[i].addr < syms[j].addr })
	}
	name := func(va uint32) string {
		i := sort.Search(len(syms), func(i int) bool { return syms[i].addr > va }) - 1
		if i >= 0 && va-syms[i].addr < syms[i].size {
			return syms[i].name
		}
		return "?"
	}

	// build caller index: target -> callers
	callers := map[uint32][]uint32{}
	for off := rxLo; off+4 <= rxHi; off += 4 {
		w := binary.LittleEndian.Uint32(buf[off:])
		if op := w >> 26; op == 2 || op == 3 {
			tgt := (w & 0x3FFFFFF) << 2
			callers[tgt] = append(callers[tgt], uint32(off)+mapBase)
		}
	}
	report := func(va uint32) []uint32 {
		cs := callers[va]
		fmt.Printf("jal/j -> %#010x (%s): %d callers\n", va, name(va), len(cs))
		for _, c := range cs {
			fmt.Printf("    %#010x  %s\n", c, name(c))
		}
		return cs
	}

	if *check {
		ok := len(callers[0x424738]) == 8 && len(callers[0x423cf8]) == 3 &&
			len(callers[0x422c68]) == 0
		fmt.Printf("CHECK %s: FUN_00424738=%d (want 8), FUN_00423CF8=%d (want 3), FUN_00422C68=%d (want 0)\n",
			map[bool]string{true: "OK", false: "FAIL"}[ok], len(callers[0x424738]), len(callers[0x423cf8]), len(callers[0x422c68]))
		if !ok {
			os.Exit(1)
		}
	}

	if *up != "" {
		v, err := strconv.ParseUint(*up, 0, 32)
		if err != nil {
			log.Fatal(err)
		}
		frontier := []uint32{uint32(v)}
		for lvl := 0; lvl < *depth && len(frontier) > 0; lvl++ {
			fmt.Printf("--- level %d (%d addresses)\n", lvl+1, len(frontier))
			var next []uint32
			seen := map[uint32]bool{}
			for _, t := range frontier {
				for _, c := range callers[t] {
					if seen[c] {
						continue
					}
					seen[c] = true
					next = append(next, c)
				}
			}
			sort.Slice(next, func(i, j int) bool { return next[i] < next[j] })
			for _, c := range next {
				fmt.Printf("    %#010x  %s\n", c, name(c))
			}
			frontier = next
		}
		return
	}
	for _, arg := range flag.Args() {
		v, err := strconv.ParseUint(arg, 0, 32)
		if err != nil {
			log.Fatal(err)
		}
		report(uint32(v))
	}
}
