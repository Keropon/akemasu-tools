// get_accessory_table — dump the game's accessory tables out of IDLLOAD.
//
// Two tables, joined by position:
//
//   - the shop list at 0x641788, 145 records of 64 bytes: four stat deltas, pointers to the
//     item's name and up to three description lines, a set id (ねこセット and friends), the
//     category (0 head, 1 body, 2 hand, 3 leg) and the index within it. Record 0 is
//     アクセサリーなし — "no accessory" — so the items are records 1..144.
//
//   - the model list at 0x5D0730, four sections 2000 bytes apart holding 48/36/36/24
//     records of 40 bytes: the item's texture POM, its model id, and two arrays of four —
//     the attach points it occupies and the accessory model's own bone for each.
//
// Item n of a category is row n of the matching section. Verified by looking at the
// textures: head rows 0/1/28/31 carry cat ears, a yellow halo, a shell with pearls and
// blue goggles, against ねこみみ / 天使のリング / 貝殻の髪飾り / スポーツゴーグル.
//
// This is where the 122-vs-144 question lands: the string pool get_ui_names reads holds 122
// accessory names, but the game has 144 items and the shop list names all of them, matching
// the wiki's count exactly. The 122-name pool is a different, shorter list.
//
// The model id is the one worn by the FIRST idol. Accessory models are one block of 146 per
// idol — head 0..49, body 50..85, hand 86..121, leg 122..145 — in the same idol order as
// the character table (haruka, iori, yayoi, azusa, chihaya, yukiho, ritsuko, makoto, ami;
// mami shares ami's). So idol i wears model + i*146. Confirmed against the accessories seen
// in savestates (docs/observed_accessories.csv): every one lands on its idol's own block.
//
//	go run ./cmd/get_accessory_table [IDLLOAD] > docs/accessory_table.csv
package main

import (
	"encoding/binary"
	"fmt"
	"github.com/Keropon/akemasu-tools/internal/cli"
	"log"
	"os"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/japanese"
)

const (
	eeHi      = 0x800000
	shopBase  = 0x641788
	shopSize  = 64
	shopCount = 145 // record 0 is "no accessory"

	mdlBase    = 0x5D0730
	mdlSize    = 40
	mdlSection = 2000 // the four sections are a fixed 50 records apart

	blockSize = 146 // accessory model ids per idol
)

var cats = []struct {
	name  string
	count int
}{{"head", 48}, {"body", 36}, {"hand", 36}, {"leg", 24}}

func main() {
	cli.Usage(0, "usage: get_accessory_table [IDLLOAD] > docs/accessory_table.csv")
	path := "data/dongles/station/fs/IDLLOAD"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	img := loadELF(path)
	w := func(a int) int { return int(int32(binary.LittleEndian.Uint32(img[a:]))) }
	dec := japanese.ShiftJIS.NewDecoder()
	str := func(va int) string {
		if va <= 0 || va >= eeHi {
			return ""
		}
		e := va
		for e < eeHi && img[e] != 0 {
			e++
		}
		s, err := dec.Bytes(img[va:e])
		if err != nil {
			return ""
		}
		return strings.TrimSpace(strings.ReplaceAll(string(s), ",", " "))
	}

	fmt.Println("slot,index,name,mdl,tex,attach,acc_bone,set,stats,desc")
	rec := 1 // shop record 0 is "no accessory"
	for c, cat := range cats {
		for i := 0; i < cat.count; i++ {
			s := shopBase + rec*shopSize
			m := mdlBase + c*mdlSection + i*mdlSize
			// The category and the index within it sit in the tail of the PREVIOUS
			// record — the struct boundary the compiler used is not the one the name
			// pointer suggests. Read them there and they agree with this split exactly.
			if got, want := w(s-shopSize+48), c; got != want {
				fmt.Fprintf(os.Stderr, "%s %d: category %d\n", cat.name, i, got)
			}
			if got := w(s - shopSize + 52); got != i {
				fmt.Fprintf(os.Stderr, "%s %d: index %d\n", cat.name, i, got)
			}
			var attach, bone []string
			for k := 0; k < 4; k++ {
				if v := w(m + 8 + k*4); v >= 0 {
					attach = append(attach, strconv.Itoa(v))
					bone = append(bone, strconv.Itoa(w(m+24+k*4)))
				}
			}
			var desc []string
			for k := 1; k < 4; k++ {
				if d := str(w(s + 16 + k*4)); d != "" {
					desc = append(desc, d)
				}
			}
			fmt.Printf("%s,%d,%s,%d,%d,%s,%s,%d,%d %d %d %d %d %d,%s\n",
				cat.name, i, str(w(s+16)), w(m+4), w(m), strings.Join(attach, " "),
				strings.Join(bone, " "), w(s+36),
				w(s), w(s+4), w(s+8), w(s+12), w(s+56), w(s+60),
				strings.Join(desc, " "))
			rec++
		}
	}
	if rec != shopCount {
		fmt.Fprintf(os.Stderr, "consumed %d shop records, expected %d\n", rec, shopCount)
	}
	fmt.Fprintf(os.Stderr, "%d accessories; idol i wears model + i*%d\n", rec-1, blockSize)
}

func loadELF(path string) []byte {
	raw, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	if len(raw) < 0x34 || string(raw[:4]) != "\x7fELF" {
		return raw
	}
	img := make([]byte, eeHi)
	phoff := int(binary.LittleEndian.Uint32(raw[0x1c:]))
	phes := int(binary.LittleEndian.Uint16(raw[0x2a:]))
	phn := int(binary.LittleEndian.Uint16(raw[0x2c:]))
	for i := 0; i < phn; i++ {
		p := raw[phoff+i*phes:]
		if binary.LittleEndian.Uint32(p) != 1 {
			continue
		}
		off := int(binary.LittleEndian.Uint32(p[4:]))
		va := int(binary.LittleEndian.Uint32(p[8:]))
		sz := int(binary.LittleEndian.Uint32(p[16:]))
		if va+sz <= len(img) && off+sz <= len(raw) {
			copy(img[va:], raw[off:off+sz])
		}
	}
	return img
}
