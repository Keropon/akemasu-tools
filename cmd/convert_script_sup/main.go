// convert_script_sup — decode THE iDOLM@STER S256 .script-sup banks.
//
// Format verified 2026-09-15 against dongles/station/fs/IDLLOAD; full trace in
// docs/commu-sup-consumer.md.
//
// Each sup = 512 sub-tables of 0x200 bytes (bank = slot index). A sub-table is a
// stream of `80 <op> <u16 BE>...` records terminated by `80 02`. The in-game
// reader is FUN_00424738 -> FUN_00424918 (an iM@S "TextToolTask" method, see the
// class method table at fs 0x4FBE0C): it copies the 0x200 sub-table to
// task+0xb8, then appends one 5-word row per record at
//
//	task+0xb08 + bank*0x1400 + row*0x14 = { kind, a, c, b, - }
//
// Record sizes and field roles are taken from the disassembly of FUN_00424918:
//
//	op 0x15 0x16 0x17 0x1a 0x27 0x29 0x3c 0x4d 0x4e -> 8 bytes, args (a,b,c)
//	op 0x23                                        -> 10 bytes, args (a,b,c,d)
//	op -> row kind: 0x15:1 0x16:2 0x17:3 0x27:4 0x23:6 0x29:8 0x3c:9 0x1a:10
//	                0x4d:11 0x4e:12
//
// Row fields as stored: a = arg[0], b = arg[1], c = arg[2] (0x23: arg[3]) or the
// bank index when the sub-table was not slot 0. The reader resyncs: a 2-byte
// step that is not a known `80 <op>` record is skipped (so padding/garbage inside
// a used slot is tolerated), which is why this tool counts skipped words instead
// of failing on them.
//
// Usage:
//
//	convert_script_sup -check                        # validate every sup, exit 1 on overrun
//	convert_script_sup -summary docs/sup-summary.csv # per-file/op counts
//	convert_script_sup -csv docs/sup-records.csv     # every record (file,slot,op,kind,args)
package main

import (
	"encoding/binary"
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	slotSize = 0x200
	term     = 0x8002 // `80 02` = end of sub-table
)

// recordSize per op (0 = not a record start).
var recSize = map[byte]int{
	0x15: 8, 0x16: 8, 0x17: 8, 0x1a: 8, 0x27: 8,
	0x29: 8, 0x3c: 8, 0x4d: 8, 0x4e: 8,
	0x23: 10, // layout rows carry a 4th argument
}

// op -> row kind as stored by FUN_00424918.
var opKind = map[byte]int{
	0x15: 1, 0x16: 2, 0x17: 3, 0x27: 4, 0x23: 6,
	0x29: 8, 0x3c: 9, 0x1a: 10, 0x4d: 11, 0x4e: 12,
}

type rec struct {
	slot, off int
	op        byte
	kind      int
	args      []uint16
}

// parseSlot walks one 0x200 sub-table the way FUN_00424738 does.
// skipped = number of 2-byte words the reader would step over without dispatching.
func parseSlot(buf []byte, slot int) (recs []rec, terminated bool, skipped int, err error) {
	i := slot
	end := min(slot+slotSize, len(buf))
	for i+2 <= end {
		if binary.BigEndian.Uint16(buf[i:i+2]) == term {
			return recs, true, skipped, nil
		}
		op := buf[i+1]
		sz, ok := recSize[op]
		if buf[i] != 0x80 || !ok {
			i += 2 // reader resync
			skipped++
			continue
		}
		if i+sz > end {
			return recs, false, skipped,
				fmt.Errorf("slot %#x: op %#02x at %#x overruns the sub-table", slot, op, i)
		}
		args := make([]uint16, 0, 4)
		for k := 2; k < sz; k += 2 {
			args = append(args, binary.BigEndian.Uint16(buf[i+k:i+k+2]))
		}
		recs = append(recs, rec{slot: slot, off: i, op: op, kind: opKind[op], args: args})
		i += sz
	}
	return recs, false, skipped, nil
}

// isPadding reports whether a region is bank filler: zeros, ASCII spaces (77
// files pad with 0x20), 0xDEADBEEF words (the tail of 0964) or stray `80 02`
// terminators left by an empty sub-table.
func isPadding(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] == 0 || b[i] == 0x20 {
			continue
		}
		if b[i] == 0x80 && i+1 < len(b) && b[i+1] == 0x02 {
			i++
			continue
		}
		if i+4 <= len(b) {
			// filler word as stored in the container: bytes af be ad de
			if string(b[i:i+4]) == "\xaf\xbe\xad\xde" {
				i += 3
				continue
			}
		}
		return false
	}
	return true
}

type fileStat struct {
	id                   string
	slots, recs, skipped int
	unterminated         int
	paddingSlots         int
	opCount              map[byte]int
}

// Golden corpus totals (docs/commu-sup-consumer.md §6) — the runnable check for
// the grammar: if any of these drift, either the data or this tool's rules are
// wrong and the docs' numbers are stale.
var goldenTotal = 414214
var goldenOps = map[byte]int{
	0x15: 85530, 0x16: 67993, 0x17: 231, 0x1a: 6, 0x23: 119261,
	0x27: 3117, 0x29: 127064, 0x3c: 10905, 0x4d: 88, 0x4e: 19,
}

func main() {
	dir := flag.String("dir", "data/extracted/script", "directory holding *.script-sup")
	check := flag.Bool("check", false, "validate all sups; exit 1 on a malformed record")
	csvOut := flag.String("csv", "", "write every record to this CSV")
	sumOut := flag.String("summary", "", "write per-file counts to this CSV")
	flag.Parse()

	names, err := filepath.Glob(filepath.Join(*dir, "*.script-sup"))
	if err != nil || len(names) == 0 {
		fmt.Fprintf(os.Stderr, "no *.script-sup in %s (%v)\n", *dir, err)
		os.Exit(2)
	}
	sort.Strings(names)

	var (
		opTotals   = map[byte]int{}
		kindTotals = map[int]int{}
		stats      []fileStat
		bad        []string
		odd        []string
		csvw       *csv.Writer
	)

	if *csvOut != "" {
		f, err := os.Create(*csvOut)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		csvw = csv.NewWriter(f)
		defer csvw.Flush()
		csvw.Write([]string{"file", "id", "slot", "offset", "op", "kind", "a", "b", "c", "d"})
	}

	for _, path := range names {
		buf, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		base := filepath.Base(path)
		st := fileStat{id: strings.TrimSuffix(base, ".script-sup"), opCount: map[byte]int{}}
		if len(buf)%slotSize != 0 {
			bad = append(bad, fmt.Sprintf("%s: size %d is not a multiple of %#x", st.id, len(buf), slotSize))
		}
		for slot := 0; slot+slotSize <= len(buf); slot += slotSize {
			if buf[slot] != 0x80 {
				if !isPadding(buf[slot : slot+slotSize]) {
					// informational: a used slot that does not begin a sub-table
					// (e.g. 1199 0x2E00 = byte-swapped `08 02`); the reader resyncs
					odd = append(odd, fmt.Sprintf("%s: slot %#x used but does not start with 0x80", st.id, slot))
				} else {
					st.paddingSlots++
				}
				continue
			}
			recs, terminated, skipped, err := parseSlot(buf, slot)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s: %v", st.id, err))
				continue
			}
			if !terminated {
				st.unterminated++
			}
			st.slots++
			st.skipped += skipped
			for _, r := range recs {
				st.recs++
				st.opCount[r.op]++
				opTotals[r.op]++
				kindTotals[r.kind]++
				if csvw != nil {
					var a [4]string
					for i, v := range r.args {
						a[i] = strconv.Itoa(int(v))
					}
					csvw.Write([]string{base, st.id, strconv.Itoa(r.slot), strconv.Itoa(r.off - slot),
						fmt.Sprintf("%#02x", r.op), strconv.Itoa(r.kind), a[0], a[1], a[2], a[3]})
				}
			}
		}
		stats = append(stats, st)
	}

	tot := func(f func(fileStat) int) int {
		n := 0
		for _, s := range stats {
			n += f(s)
		}
		return n
	}
	fmt.Printf("files=%d sub-tables=%d records=%d skippedWords=%d unterminated=%d filesWithIssue=%d\n",
		len(stats), tot(func(s fileStat) int { return s.slots }), tot(func(s fileStat) int { return s.recs }),
		tot(func(s fileStat) int { return s.skipped }), tot(func(s fileStat) int { return s.unterminated }), len(bad))
	fmt.Println("records per op (-> row kind):")
	for _, op := range sortedBytes(opTotals) {
		fmt.Printf("  op %#02x -> kind %-2d : %d\n", op, opKind[op], opTotals[op])
	}
	if len(bad) > 0 {
		fmt.Printf("ISSUES (%d), first 10:\n", len(bad))
		for i, s := range bad {
			if i == 10 {
				break
			}
			fmt.Println("  " + s)
		}
	}
	if *sumOut != "" {
		f, err := os.Create(*sumOut)
		if err != nil {
			log.Fatal(err)
		}
		w := csv.NewWriter(f)
		ops := []byte{0x15, 0x16, 0x17, 0x1a, 0x23, 0x27, 0x29, 0x3c, 0x4d, 0x4e}
		hdr := []string{"id", "sub_tables", "records", "skipped_words", "unterminated"}
		for _, op := range ops {
			hdr = append(hdr, fmt.Sprintf("op%02x_kind%d", op, opKind[op]))
		}
		w.Write(hdr)
		for _, s := range stats {
			row := []string{s.id, strconv.Itoa(s.slots), strconv.Itoa(s.recs),
				strconv.Itoa(s.skipped), strconv.Itoa(s.unterminated)}
			for _, op := range ops {
				row = append(row, strconv.Itoa(s.opCount[op]))
			}
			w.Write(row)
		}
		w.Flush()
		f.Close()
		fmt.Printf("wrote %s (%d files)\n", *sumOut, len(stats))
	}
	if len(odd) > 0 {
		fmt.Printf("odd slots (%d, resynced by the reader), first 5:\n", len(odd))
		for i, s := range odd {
			if i == 5 {
				break
			}
			fmt.Println("  " + s)
		}
	}
	if *check {
		ok := true
		if tot(func(s fileStat) int { return s.recs }) != goldenTotal {
			fmt.Printf("CHECK FAIL: total records %d != golden %d\n", tot(func(s fileStat) int { return s.recs }), goldenTotal)
			ok = false
		}
		for op, want := range goldenOps {
			if opTotals[op] != want {
				fmt.Printf("CHECK FAIL: op %#02x count %d != golden %d\n", op, opTotals[op], want)
				ok = false
			}
		}
		if len(bad) > 0 {
			fmt.Printf("CHECK FAIL: %d malformed sub-tables\n", len(bad))
			ok = false
		}
		if !ok {
			os.Exit(1)
		}
		fmt.Println("CHECK OK: grammar + golden corpus counts match")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func sortedBytes(m map[byte]int) []byte {
	out := make([]byte, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
