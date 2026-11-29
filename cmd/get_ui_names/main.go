// get_ui_names — extract the in-game costume and accessory name lists from IDLLOAD.
//
// The names live in a Shift-JIS string pool: NUL-terminated, each entry aligned to the next
// 8-byte boundary. Costumes come first (36, in the same order as the project-imas wiki:
// CUTE & GIRLY, COOL & SEXY, COSMIC & FUNNY), then the four accessory slots (HEAD, BODY,
// HAND, LEG) in one continuous run.
//
// The pool is located by content, not address, so it survives the build shift.
// Note the game's wording differs slightly from the wiki in places (天使の輪 vs 天使のリング,
// ライトヘルメット vs 探検ヘルメット) — these are the game's own strings.
//
// This gives canonical INDICES for costumes and accessories. Tying an index to its mdl/POM
// assets is not solved for every item — see docs/costumes.md.
//
//	go run ./cmd/get_ui_names [IDLLOAD] > docs/ui_names.csv
package main

import (
	"bytes"
	"fmt"
	"github.com/Keropon/akemasu-tools/internal/cli"
	"log"
	"os"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/transform"
)

// Section anchors and counts. Anchors are the game's own first item for each list; counts
// were read off the pool, NOT taken from the wiki. Two things differ from the wiki:
//   - the wiki's first Body item (ねこしっぽ) and first Leg item (ヒーローブーツ) do not
//     occur in this pool at all — the game starts those lists elsewhere and names Hero Boots
//     戦隊ものブーツ.
//   - the pool holds 122 accessories (43/30/29/20), where the wiki lists 144 (48/36/36/24).
//
// After the 36 costumes the pool continues into song titles, then resumes with the
// accessories at ねこみみ; after the last Leg item it runs into stat names and asserts.
var anchors = []struct {
	name, first string
	count       int
}{
	{"costume", "スノーストロベリー", 36},
	{"head", "ねこみみ", 43},
	{"body", "天使の羽根", 30},
	{"hand", "ヒーローグローブ", 29},
	{"leg", "戦隊ものブーツ", 20},
}

func main() {
	cli.Usage(0, "usage: get_ui_names [IDLLOAD] > docs/ui_names.csv")
	path := "data/dongles/station/fs/IDLLOAD"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	b, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	enc, dec := japanese.ShiftJIS.NewEncoder(), japanese.ShiftJIS.NewDecoder()
	sjis := func(s string) []byte {
		v, _, err := transform.Bytes(enc, []byte(s))
		if err != nil {
			log.Fatal(err)
		}
		return v
	}
	next := func(o int) (string, int) { // read one entry, return it and the next offset
		e := bytes.IndexByte(b[o:], 0)
		if e <= 0 {
			return "", -1
		}
		txt, _, err := transform.Bytes(dec, b[o:o+e])
		if err != nil {
			return "", -1
		}
		o += e + 1
		for o%8 != 0 {
			o++
		}
		for o < len(b) && b[o] == 0 { // skip all-zero filler slots
			o += 8
		}
		return string(txt), o
	}

	fmt.Println("section,index,offset,name")
	for _, a := range anchors {
		o := bytes.Index(b, sjis(a.first))
		if o < 0 {
			fmt.Fprintf(os.Stderr, "anchor %q (%s) not found\n", a.first, a.name)
			continue
		}
		for i := 0; i < a.count && o > 0; i++ {
			s, nx := next(o)
			if nx < 0 {
				break
			}
			fmt.Printf("%s,%d,%08X,%s\n", a.name, i, o, s)
			o = nx
		}
		fmt.Fprintf(os.Stderr, "%-8s %2d entries, ends at %08X\n", a.name, a.count, o)
	}
}
