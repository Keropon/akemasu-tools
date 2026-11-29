// get_model_anims — extract the per-model animation bundles from IDLLOAD.
//
// Each bundle is a run of u32 asset ids in .data: [mdl, idleAnm, then N*3 song anms].
// The song anms come in GROUPS OF 3 — three variants of the same routine, one per stage
// position (three idols perform together).
//
//	go run ./cmd/get_model_anims [IDLLOAD] > docs/model_anims.csv
//
// Output: mdl,idle,group,part,anm
package main

import (
	"encoding/binary"
	"fmt"
	"github.com/Keropon/akemasu-tools/internal/cli"
	"log"
	"os"
	"sort"
)

const (
	eeHi   = 0x800000
	maxID  = 9458
	minRun = 8
)

func main() {
	cli.Usage(0, "usage: get_model_anims [IDLLOAD] > docs/model_anims.csv")
	path := "data/dongles/station/fs/IDLLOAD"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	// map to vaddrs so offsets match the rest of the docs
	img := raw
	if len(raw) > 0x34 && string(raw[:4]) == "\x7fELF" {
		img = make([]byte, eeHi)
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
	}
	u32 := func(o int) int { return int(binary.LittleEndian.Uint32(img[o:])) }
	ok := func(v int) bool { return v > 0 && v <= maxID }

	fmt.Println("mdl,idle,group,part,anm")
	seen := map[int]bool{}
	for a := 0x400000; a < eeHi-4; a += 4 {
		if !ok(u32(a)) || ok(u32(a-4)) {
			continue
		}
		n := 0
		for a+n*4 < eeHi && ok(u32(a+n*4)) {
			n++
		}
		// Two shapes seen: [mdl, idle, 3k anms] and, more commonly, a 2-word prefix
		// [entryIdx, group, mdl, idle, 3k anms]. Pick by whether the first words look like
		// small indices and the third like a model id.
		if n >= minRun {
			base := -1
			if n >= 10 && (n-4)%3 == 0 && u32(a) < 500 && u32(a+4) < 100 && u32(a+8) > 1000 {
				base = 2
			} else if (n-2)%3 == 0 && u32(a) > 1000 {
				base = 0
			}
			if base >= 0 {
				mdl, idle := u32(a+base*4), u32(a+(base+1)*4)
				if !seen[mdl] {
					seen[mdl] = true
					for i := base + 2; i < n; i++ {
						k := i - (base + 2)
						fmt.Printf("%d,%d,%d,%d,%d\n", mdl, idle, k/3, k%3, u32(a+i*4))
					}
				}
			}
		}
		a += n * 4
	}
	_ = sort.Ints
}
