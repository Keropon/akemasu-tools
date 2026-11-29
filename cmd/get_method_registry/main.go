// get_method_registry — dump dongles/station/fs/IDLLOAD's method-registration table.
//
// Found 2026-09-15 while resolving handoff item 2. The table lives in an
// APPENDED blob beyond the last section described by the ELF section table
// (file >= 0x5873dd, i.e. past .shstrtab and past the RW LOAD segment's filesz
// 0x56bb0e), so section-based tools report it as unmapped. Use file offsets.
//
// Record (0x28 bytes, ids ascending, 1382 records at file 0x587448..0x594c38; more
// tables follow, e.g. one with field +0x18 == 3 and RW-segment addresses):
//
//	+0x00 u32 0     +0x04 u32 0    +0x08 u32 8   +0x0c u32 0   (one entry has 1)
//	+0x10 u32 id    +0x14 u32 1    +0x18 u32 6
//	+0x1c u32 method address        (e.g. 0x49e490 = a __tf/virtual-method stub)
//	+0x20 u32 method file offset    (== address - 0x1ff000, verified)
//	+0x24 u32 method size
//
// So "id 8062 + addr 0x49e490" is a METHOD id, not a commu script id — the
// handoff's "candidate requirement descriptor [8062, 1, 6, handler]" is a row of
// this registry (handoff item 2: the 0x787f88 dump was right, 0x697f88 wrong).
//
// Usage:
//
//	get_method_registry -check                       # validate against golden counts
//	get_method_registry -csv docs/method-registry.csv
package main

import (
	"encoding/binary"
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
)

type entry struct {
	off     int
	id      uint32
	addr    uint32
	fileoff uint32
	size    uint32
}

func main() {
	elfPath := flag.String("elf", "data/dongles/station/fs/IDLLOAD", "game ELF")
	symPath := flag.String("syms", "data/dongles/station/fs/IDLLOAD.syms.csv", "addr,size,name CSV for method names")
	csvOut := flag.String("csv", "", "write the registry to this CSV")
	check := flag.Bool("check", false, "validate record count / id range")
	flag.Parse()

	buf, err := os.ReadFile(*elfPath)
	if err != nil {
		log.Fatal(err)
	}
	names := map[uint32]string{}
	if b, err := os.ReadFile(*symPath); err == nil {
		for _, row := range parseCSV(string(b)) {
			if len(row) < 3 || row[0] == "addr" {
				continue
			}
			if a, err := strconv.ParseUint(row[0], 16, 32); err == nil {
				names[uint32(a)] = row[2]
			}
		}
	}

	var entries []entry
	for off := 0; off+0x28 <= len(buf); off += 4 {
		if binary.LittleEndian.Uint32(buf[off:]) != 0 ||
			binary.LittleEndian.Uint32(buf[off+4:]) != 0 ||
			!(binary.LittleEndian.Uint32(buf[off+8:]) == 8 || binary.LittleEndian.Uint32(buf[off+8:]) == 1) ||
			binary.LittleEndian.Uint32(buf[off+0xc:]) != 0 ||
			binary.LittleEndian.Uint32(buf[off+0x14:]) != 1 ||
			binary.LittleEndian.Uint32(buf[off+0x18:]) != 6 {
			continue
		}
		addr := binary.LittleEndian.Uint32(buf[off+0x1c:])
		fo := binary.LittleEndian.Uint32(buf[off+0x20:])
		if addr < 0x200000 || addr > 0x4c0000 || fo != addr-0x1ff000 {
			continue
		}
		entries = append(entries, entry{off, binary.LittleEndian.Uint32(buf[off+0x10:]), addr, fo,
			binary.LittleEndian.Uint32(buf[off+0x24:])})
		off += 0x28 - 4 // step over the record
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].off < entries[j].off })

	first, last := entries[0], entries[len(entries)-1]
	fmt.Printf("method registry: %d records, file %#x..%#x, ids %d..%d, ascending=%v\n",
		len(entries), first.off, last.off, first.id, last.id, ascending(entries))
	if *csvOut != "" {
		f, err := os.Create(*csvOut)
		if err != nil {
			log.Fatal(err)
		}
		w := csv.NewWriter(f)
		w.Write([]string{"id", "method_addr", "file_offset", "size", "name"})
		for _, e := range entries {
			w.Write([]string{strconv.FormatUint(uint64(e.id), 10), fmt.Sprintf("%#010x", e.addr),
				fmt.Sprintf("%#x", e.fileoff), fmt.Sprintf("%#x", e.size), names[e.addr]})
		}
		w.Flush()
		f.Close()
		fmt.Printf("wrote %s\n", *csvOut)
	}
	if *check {
		if len(entries) != 1382 || first.id != 62 || last.id != 56981 || !ascending(entries) {
			fmt.Printf("CHECK FAIL: %d records, ids %d..%d, ascending=%v\n",
				len(entries), first.id, last.id, ascending(entries))
			os.Exit(1)
		}
		fmt.Println("CHECK OK: 1382 records, ids 62..56981, ascending")
	}
}

func ascending(e []entry) bool {
	for i := 1; i < len(e); i++ {
		if e[i].id <= e[i-1].id {
			return false
		}
	}
	return true
}

// minimal CSV splitter (no quoting in the syms file, which has no commas in names)
func parseCSV(s string) [][]string {
	var out [][]string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '\n' {
			line := s[start:i]
			start = i + 1
			if line == "" {
				continue
			}
			var row []string
			fs := 0
			for j := 0; j <= len(line); j++ {
				if j == len(line) || line[j] == ',' {
					row = append(row, line[fs:j])
					fs = j + 1
				}
			}
			out = append(out, row)
		}
	}
	return out
}
