// get_item_stats dumps the two static per-item stat tables in dongles/station/fs/IDLLOAD
// (S256 iDOLM@STER, ver.D) — the data the project hunted for as "not in IDLLOAD".
//
// Table A — costumes, va 0x643C80 (fs 0x444C80), 36 records x 0x34:
//
//	+0x00 name ptr (SJIS)   +0x04/+0x08/+0x0C sub-table ptrs (constant per group of 12)
//	+0x10 V  +0x14 D  +0x18 Vi   +0x1C capV +0x20 capD +0x24 capVi   +0x28 class {0,1,2,3,6}
//	FUN_003105D0(index) orders the three stat values (the rank shown on the item screen);
//	FUN_00310558(index) reads +0x28 (the class the producer card carries as 36 flags).
//
// Table B — accessories, va 0x6417B8 (fs 0x4427B8), 144 records x 0x40 inside a
// 176-slot array (the card's 176-bit ownership payload indexes it; the accessors
// special-case index 0xB0 = 176):
//
//	+0x00 flag (0)   +0x04 item index (restarts per category)   +0x08..+0x1C stats/caps
//	+0x08 Vocal  +0x0C Dance  +0x10 Visual
//	+0x14 capV   +0x18 capD   +0x1C capVi
//	+0x20 name ptr  +0x24/+0x28/+0x2C description lines (SJIS)
//	+0x30 class {0,1,2,3,5,6}   +0x34 set id
//	The item index (+0x04) restarts at 0 every 48/36/36/24 records -> head/body/
//	hand/leg. FUN_003101B0(i)/FUN_003101D8(i) read +0x00/+0x04, FUN_003102F8(i)
//	reads +0x30 (the class), all from live card/inventory code.
//
// VERIFICATION (why the field order is trusted): each record's own description
// names the stat that carries the largest of the three values ("ボーカルイメージ
// がアップ", "ダンスイメージ..." etc). 144 of the 144 records agree; `-check`
// re-runs that semantic test and fails if it drops below 138.
//
// 36 costumes + 144 accessories = 180 — the UI lists carry 179 item slots
// (costume 36 + head 49 + body 34 + hand 36 + leg 24): the counts are within one
// slot and the per-section splits differ (head 48 vs 49, body 36 vs 34). The name
// pools differ too (UI 天使の輪 vs table 天使のリング), i.e. the ELF holds two
// revisions of the accessory set; the costume lists match 36/36. So a name join
// for accessories would be guessing — see docs/idlload.md.
//
// usage: get_item_stats [-csv docs/item-stats.csv] [-check]
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"golang.org/x/text/encoding/japanese"
	"os"
	"strings"
)

const (
	mapBase = 0x1FF000
	rxNone  = 0xFFFFFFFF

	coatVA     = 0x643C80
	coatStride = 0x34
	coatCount  = 36

	accVA     = 0x6417B8
	accStride = 0x40
	accCount  = 144
)

var statNames = [3]string{"vocal", "dance", "visual"}

// byte-level SJIS patterns, filled from the UTF-8 source literals at startup
// (the file's strings are Shift-JIS, converted the same way as the CSV).
var statJP = [3][]byte{}

var statJPUTF8 = [3]string{"ボーカル", "ダンス", "ビジュアル"}

func toSJIS(s string) []byte {
	b, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte(s))
	if err != nil {
		fmt.Fprintln(os.Stderr, "to SJIS:", err)
		os.Exit(2)
	}
	return b
}

func toUTF8(b []byte) string {
	out, err := japanese.ShiftJIS.NewDecoder().Bytes(b)
	if err != nil {
		fmt.Fprintln(os.Stderr, "to UTF-8:", err)
		os.Exit(2)
	}
	return string(out)
}

type record struct {
	kind  string // "costume" | "accessory"
	idx   int    // index within the table
	cat   int    // category group (0-3 for accessories, -1 for costumes)
	seq   int    // index within the category
	class int
	setID int
	stats [3]int
	caps  [3]int
	name  []byte
	descs [3][]byte
}

func u32(b []byte, off int) uint32 { return binary.LittleEndian.Uint32(b[off:]) }
func i32(b []byte, off int) int    { return int(int32(binary.LittleEndian.Uint32(b[off:]))) }

// strAt reads a NUL-terminated SJIS string at the VA, or nil if the pointer is
// not a plausible in-file string pointer.
func strAt(data []byte, va uint32) []byte {
	if va < 0x600000 || va >= 0x800000 {
		return nil
	}
	o := int(va) - mapBase
	if o <= 0 || o >= len(data)-2 {
		return nil
	}
	end := bytes.IndexByte(data[o:], 0)
	if end <= 0 || end > 60 {
		return nil
	}
	s := data[o : o+end]
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return nil
		}
	}
	return s
}

func costumes(data []byte) []record {
	base := coatVA - mapBase
	var out []record
	for i := 0; i < coatCount; i++ {
		b := base + i*coatStride
		r := record{kind: "costume", idx: i, cat: -1, class: i32(data, b+0x28)}
		for k := 0; k < 3; k++ {
			r.stats[k] = i32(data, b+0x10+k*4)
			r.caps[k] = i32(data, b+0x1C+k*4)
		}
		r.name = strAt(data, u32(data, b))
		out = append(out, r)
	}
	return out
}

func accessories(data []byte) []record {
	base := accVA - mapBase
	var out []record
	cat, seq := 0, 0
	for i := 0; i < accCount; i++ {
		b := base + i*accStride
		r := record{
			kind:  "accessory",
			idx:   i,
			class: i32(data, b+0x30),
			setID: i32(data, b+0x34),
		}
		if s := i32(data, b+0x04); s == 0 && i != 0 { // item index restarts per category
			cat++
			seq = 0
		}
		r.cat, r.seq = cat, seq
		seq++
		for k := 0; k < 3; k++ {
			r.stats[k] = i32(data, b+0x08+k*4)
			r.caps[k] = i32(data, b+0x14+k*4)
		}
		r.name = strAt(data, u32(data, b+0x20))
		for k := 0; k < 3; k++ {
			r.descs[k] = strAt(data, u32(data, b+0x24+k*4))
		}
		out = append(out, r)
	}
	return out
}

// descNamesMaxStat is the semantic self-test: the description must name the stat
// whose value is the largest of the three.
func descNamesMaxStat(r record) bool {
	blob := append([]byte{}, r.name...)
	for _, d := range r.descs {
		blob = append(blob, d...)
	}
	best := 0
	for k := 1; k < 3; k++ {
		if r.stats[k] > r.stats[best] {
			best = k
		}
	}
	return bytes.Contains(blob, statJP[best])
}

func main() {
	elf := flag.String("elf", "data/dongles/station/fs/IDLLOAD", "ELF to read")
	csvOut := flag.String("csv", "", "write the UTF-8 CSV to this path")
	check := flag.Bool("check", false, "verify counts, spot values and description/stat agreement")
	flag.Parse()

	for i, s := range statJPUTF8 {
		statJP[i] = toSJIS(s)
	}

	data, err := os.ReadFile(*elf)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if len(data) < accVA-mapBase+accCount*accStride {
		fmt.Fprintln(os.Stderr, *elf+": too short")
		os.Exit(2)
	}
	coats := costumes(data)
	accs := accessories(data)

	if *check {
		bad := 0
		fail := func(f string, a ...interface{}) { fmt.Printf("MISMATCH "+f+"\n", a...); bad++ }
		if n := len(coats); n != coatCount {
			fail("costume records: got %d want %d", n, coatCount)
		}
		if n := len(accs); n != accCount {
			fail("accessory records: got %d want %d", n, accCount)
		}
		// category split (index-in-category restarts)
		var sizes []int
		for _, r := range accs {
			if r.seq == 0 {
				sizes = append(sizes, 0)
			}
			sizes[len(sizes)-1]++
		}
		if fmt.Sprint(sizes) != "[48 36 36 24]" {
			fail("accessory category sizes: got %v want [48 36 36 24]", sizes)
		}
		// spot values, hand-read from the raw file and the JP descriptions
		spot := []struct {
			kind string
			idx  int
			name string
			st   [3]int
		}{
			{"costume", 0, "スノーストロベリー", [3]int{40, 24, -4}},
			{"costume", 2, "ゴシックプリンセス", [3]int{60, 32, -8}},
			{"accessory", 0, "ねこみみ", [3]int{43, 16, -5}},
			{"accessory", 1, "天使のリング", [3]int{32, -11, 85}},
			{"accessory", 4, "悪魔のツノ", [3]int{-5, 43, 16}},
			{"accessory", 143, "宝石アンクル", [3]int{85, 32, -11}},
		}
		for _, s := range spot {
			recs := accs
			if s.kind == "costume" {
				recs = coats
			}
			r := recs[s.idx]
			if toUTF8(r.name) != s.name {
				fail("%s[%d] name: got %q want %q", s.kind, s.idx, r.name, s.name)
			}
			if r.stats != s.st {
				fail("%s[%d] stats: got %v want %v", s.kind, s.idx, r.stats, s.st)
			}
		}
		// semantic test on the accessories (the ones carrying descriptions)
		agree := 0
		for _, r := range accs {
			if r.name == nil {
				fail("accessory[%d] has no name pointer", r.idx)
				continue
			}
			if descNamesMaxStat(r) {
				agree++
			}
		}
		if agree < 138 {
			fail("description names the max stat in only %d/%d records (want >= 138)", agree, accCount)
		}
		if bad != 0 {
			fmt.Println("CHECK FAILED")
			os.Exit(1)
		}
		fmt.Printf("CHECK OK: %d costumes + %d accessories, categories %v, %d/%d descriptions name the boosted stat\n",
			len(coats), len(accs), sizes, agree, len(accs))
		return
	}

	var buf bytes.Buffer
	w := func(cols ...string) { buf.WriteString(strings.Join(cols, ",") + "\r\n") }
	col := func(vals ...interface{}) []string {
		out := make([]string, len(vals))
		for i, v := range vals {
			out[i] = fmt.Sprint(v)
		}
		return out
	}
	writeRec := func(r record) {
		hdr := []string{r.kind, fmt.Sprint(r.idx), fmt.Sprint(r.cat), fmt.Sprint(r.seq), fmt.Sprint(r.class), fmt.Sprint(r.setID)}
		for k := 0; k < 3; k++ {
			hdr = append(hdr, fmt.Sprint(r.stats[k]))
		}
		for k := 0; k < 3; k++ {
			hdr = append(hdr, fmt.Sprint(r.caps[k]))
		}
		hdr = append(hdr, string(r.name))
		for _, d := range r.descs {
			hdr = append(hdr, string(d))
		}
		w(hdr...)
	}

	head := []string{"kind", "idx", "cat", "seq", "class", "set_id"}
	for _, s := range statNames {
		head = append(head, s)
	}
	for _, s := range statNames {
		head = append(head, "cap_"+s)
	}
	head = append(head, "name_jp", "desc1", "desc2", "desc3")
	w(head...)
	for _, r := range coats {
		writeRec(r)
	}
	for _, r := range accs {
		writeRec(r)
	}
	_ = col

	if *csvOut == "" {
		os.Stdout.WriteString("\ufeff")
		os.Stdout.Write(buf.Bytes())
		return
	}
	final := append([]byte("\xef\xbb\xbf"), toUTF8(buf.Bytes())...)
	_ = rxNone
	if err := os.WriteFile(*csvOut, final, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fmt.Printf("wrote %s (%d records: %d costumes + %d accessories, UTF-8 with BOM)\n",
		*csvOut, len(coats)+len(accs), len(coats), len(accs))
}
