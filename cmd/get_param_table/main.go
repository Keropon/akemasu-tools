// get_param_table dumps the per-idol parameter bonus table at va 0x63FCE0 in
// dongles/station/fs/IDLLOAD (S256 iDOLM@STER).
//
// Structure (established 2026-09-15 from FUN_002FADE8):
//
//	66 rows x 10 int32, stride 0x28. Columns 0..8 = the nine idols (the game has
//	exactly nine), column 9 = a small trailing value (level/count, 1..5 seen).
//	Rows 0..51 are populated, rows 52..65 are all zero (padding up to the float
//	table that follows at va 0x640700).
//	FUN_002FADE8(ctx=0x64F938, charidx|-1, paramRow, 1) applies table[paramRow]
//	[unit-member] to the character's parameters, where `unit-member` comes from
//	the member slots at ctx+0x34/+0x4C/+0x64 (value 9 = empty slot, applied for
//	i = 0..2). `paramRow` is a **parameter index** (the -calls scan sees 41
//	distinct values 1..50, max 50 < the 52 populated rows — the invariant the
//	-check mode enforces).
//
//	-calls caveat: the param argument is read as the nearest `li a2,imm` at the
//	call site looking back 8 words; branch-conditional sites have a second value
//	(reported as param_alt, e.g. 0x24C680 = 19 or 20). It is a documented
//	approximation, not a dataflow analysis.
//
// usage: get_param_table [-csv out.csv] [-check] [-calls [-calls-csv out.csv]]
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
)

const (
	mapBase = 0x1FF000 // va = fileoff + mapBase
	tableVA = 0x63FCE0
	rows    = 66
	cols    = 10
	stride  = 0x28 // 10 * 4
)

// golden spot values (verified against the raw file 2026-09-15)
var golden = map[int][]int32{
	0:  {2, 1, 3, 2, 1, 1, 1, 2, 3, 1},
	8:  {3, 3, 3, 3, 3, 3, 3, 3, 3, 1},
	11: {8, 8, 8, 8, 8, 8, 8, 8, 8, 2},
	12: {24, 24, 24, 24, 24, 24, 24, 24, 24, 4},
	38: {-8, -8, -8, -8, -8, -8, -8, -8, -8, 5},
}

var idolNames = []string{"haruka", "iori", "yayoi", "chihaya", "azusa", "yukiho", "ritsuko", "makoto", "ami_mami"}

// FUN_002FADE8(ctx, charidx, paramRow, flag) — the applier. Arg registers:
// a0=4, a1=5 (charidx, -1 = every member), a2=6 (the table row = parameter
// index).
const applyFuncVA = 0x2FADE8

// golden parameter indices observed at the -calls sites (verified 2026-09-15).
var goldenParams = []int{1, 2, 3, 4, 9, 11, 12, 13, 14, 17, 18, 19, 20, 21, 22, 23, 24, 25,
	26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 50}

// liRI reports an `addiu rt, zero, imm` (== li rt, imm) load-immediate.
func liRI(w uint32) (reg, val int, ok bool) {
	op := int(w >> 26)
	rs := int((w >> 21) & 31)
	rt := int((w >> 16) & 31)
	if op == 0x09 && rs == 0 && rt != 0 {
		return rt, int(int16(w & 0xFFFF)), true
	}
	return 0, 0, false
}

// argBefore finds the nearest `li <reg>, imm` at a call site: the delay slot
// (site+4) first, then the 8 instructions before it.
func argBefore(b []byte, site, reg int) (int, bool) {
	order := []int{site + 4}
	for k := 1; k <= 8; k++ {
		order = append(order, site-4*k)
	}
	for _, o := range order {
		if o < 0 || o+4 > len(b) {
			continue
		}
		w := uint32(b[o]) | uint32(b[o+1])<<8 | uint32(b[o+2])<<16 | uint32(b[o+3])<<24
		if r, v, ok := liRI(w); ok && r == reg {
			return v, true
		}
	}
	return 0, false
}

// calls lists every `jal FUN_002FADE8` site with its charidx/param arguments.
// A site can be branch-conditional (two paths set different param ids before
// the same call, e.g. 0x24C680 = 19 or 20), so every param immediate inside the
// window is reported, not just the nearest one.
func calls(b []byte) [][4]int {
	var out [][4]int
	word := func(o int) uint32 {
		return uint32(b[o]) | uint32(b[o+1])<<8 | uint32(b[o+2])<<16 | uint32(b[o+3])<<24
	}
	for off := 0x1000; off < 0x2AC2E0; off += 4 {
		w := word(off)
		if w>>26 != 3 || (w&0x3FFFFFF)<<2 != applyFuncVA {
			continue
		}
		primary, alt := 0, 0
		for k := 8; k >= 0; k-- { // nearest-first: delay slot, then up to 8 back
			o := off + 4 - 4*k
			if o < 0 {
				continue
			}
			if r, v, ok := liRI(word(o)); ok && r == 6 {
				if primary == 0 {
					primary = v
				} else if v != primary && alt == 0 {
					alt = v
				}
			}
		}
		charidx, ok := argBefore(b, off, 5)
		if !ok {
			charidx = 99 // loaded from memory (register-relative) — not an immediate
		}
		out = append(out, [4]int{off + mapBase, charidx, primary, alt})
	}
	return out
}

func cell(b []byte, row, col int) int32 {
	i := tableVA - mapBase + row*stride + col*4
	return int32(uint32(b[i]) | uint32(b[i+1])<<8 | uint32(b[i+2])<<16 | uint32(b[i+3])<<24)
}

func main() {
	path := flag.String("elf", "data/dongles/station/fs/IDLLOAD", "ELF to read")
	csvOut := flag.String("csv", "", "write CSV to this path")
	check := flag.Bool("check", false, "verify the table against golden values")
	doCalls := flag.Bool("calls", false, "list the FUN_002FADE8 call sites (param indices)")
	callsCSV := flag.String("calls-csv", "", "write the call-site CSV to this path")
	flag.Parse()

	data, err := os.ReadFile(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if len(data) < tableVA-mapBase+rows*stride {
		fmt.Fprintf(os.Stderr, "%s too short\n", *path)
		os.Exit(2)
	}

	if *doCalls {
		sites := calls(data)
		seen := map[int]bool{}
		for _, s := range sites {
			if s[2] != 0 {
				seen[s[2]] = true
			}
			if s[3] != 0 {
				seen[s[3]] = true
			}
		}
		got := make([]int, 0, len(seen))
		for p := range seen {
			got = append(got, p)
		}
		sort.Ints(got)
		maxP := 0
		if len(got) > 0 {
			maxP = got[len(got)-1]
		}
		if *callsCSV != "" {
			f, err := os.Create(*callsCSV)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
			w := csv.NewWriter(f)
			w.Write([]string{"site_va", "charidx", "param_index", "param_alt"})
			for _, s := range sites {
				w.Write([]string{fmt.Sprintf("%#010x", s[0]), strconv.Itoa(s[1]),
					strconv.Itoa(s[2]), strconv.Itoa(s[3])})
			}
			w.Flush()
			f.Close()
			fmt.Printf("wrote %s (%d sites)\n", *callsCSV, len(sites))
		}
		fmt.Printf("%d call sites; %d distinct param indices %v; max %d (table rows %d, populated 52)\n",
			len(sites), len(got), got, maxP, rows)
		if *check {
			bad := 0
			if !slices.Equal(got, goldenParams) {
				fmt.Printf("MISMATCH param set:\n  got  %v\n  want %v\n", got, goldenParams)
				bad++
			}
			if maxP >= 52 {
				fmt.Printf("MISMATCH max param index %d >= populated rows 52\n", maxP)
				bad++
			}
			if bad != 0 {
				fmt.Println("CHECK FAILED")
				os.Exit(1)
			}
			fmt.Printf("CHECK OK: %d call sites, param indices match golden, max %d < 52 populated rows\n", len(sites), maxP)
		}
		return
	}

	if *check {
		bad := 0
		for row, want := range golden {
			for c, w := range want {
				if got := cell(data, row, c); got != w {
					fmt.Printf("MISMATCH row %d col %d: got %d want %d\n", row, c, got, w)
					bad++
				}
			}
		}
		populated := 0
		for r := 0; r < rows; r++ {
			nz := false
			for c := 0; c < cols; c++ {
				if cell(data, r, c) != 0 {
					nz = true
				}
			}
			if nz {
				populated++
			}
		}
		if populated != 52 {
			fmt.Printf("MISMATCH populated rows: got %d want 52\n", populated)
			bad++
		}
		if bad != 0 {
			fmt.Println("CHECK FAILED")
			os.Exit(1)
		}
		fmt.Printf("CHECK OK: %d rows x %d cols @ va %#x, %d populated, %d golden cells match\n",
			rows, cols, tableVA, populated, len(golden)*cols)
		return
	}

	if *csvOut != "" {
		f, err := os.Create(*csvOut)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		defer f.Close()
		w := csv.NewWriter(f)
		hdr := append([]string{"row"}, idolNames...)
		hdr = append(hdr, "trailing")
		w.Write(hdr)
		for r := 0; r < rows; r++ {
			rec := []string{strconv.Itoa(r)}
			for c := 0; c < cols; c++ {
				rec = append(rec, strconv.Itoa(int(cell(data, r, c))))
			}
			w.Write(rec)
		}
		w.Flush()
		fmt.Printf("wrote %s (%d rows)\n", *csvOut, rows)
		return
	}

	fmt.Printf("table @ va %#x (fs %#x): %d rows x %d cols, stride %#x\n", tableVA, tableVA-mapBase, rows, cols, stride)
	for r := 0; r < rows; r++ {
		fmt.Printf("%3d:", r)
		for c := 0; c < cols; c++ {
			fmt.Printf(" %4d", cell(data, r, c))
		}
		fmt.Println()
	}
}
