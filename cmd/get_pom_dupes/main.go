// get_pom_dupes — group POMs that are byte-identical in pixel data.
//
// 496 of the 3137 POMs are exact duplicates of another. Most are one skin or trim sheet
// copied into every costume block, but the important case is the twins: ami's and mami's
// costume textures are the same files under two ids (POM n and n+132), so a texture
// identified out of RAM by content — which is all a savestate lets you do — cannot say
// which of the two it was. This maps every id to the lowest id with the same pixels, so
// savestate-derived texture lists can be compared with the ones in IDLLOAD.
//
//	go run ./cmd/get_pom_dupes [pomdir] > docs/pom_dupes.csv
//
// Output: id,canonical — only for ids that have a duplicate.
package main

import (
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"github.com/Keropon/akemasu-tools/internal/cli"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func main() {
	cli.Usage(0, "usage: get_pom_dupes [pomdir] > docs/pom_dupes.csv")
	dir := "data/extracted/gfx/pom"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.pom"))
	byPix := map[[20]byte][]int{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil || len(b) < 0x40 || string(b[:4]) != "POM\x00" {
			continue
		}
		// header: +0x1A palette count less one, +0x22 bit 0x40 = 4bpp. The CLUTs come
		// first and are patched at load, so only what follows them identifies the image.
		pal := int(binary.LittleEndian.Uint16(b[0x1A:])) + 1
		bpp := 8
		if b[0x22]&0x40 != 0 {
			bpp = 4
		}
		pix := 0x40 + pal*(1<<bpp)*4
		if pix > len(b) {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".pom"))
		if err != nil {
			continue
		}
		byPix[sha1.Sum(b[pix:])] = append(byPix[sha1.Sum(b[pix:])], id)
	}
	var out [][2]int
	for _, ids := range byPix {
		if len(ids) < 2 {
			continue
		}
		sort.Ints(ids)
		for _, id := range ids[1:] {
			out = append(out, [2]int{id, ids[0]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	fmt.Println("id,canonical")
	for _, p := range out {
		fmt.Printf("%d,%d\n", p[0], p[1])
	}
	fmt.Fprintf(os.Stderr, "%d duplicate ids in %d files\n", len(out), len(files))
}
