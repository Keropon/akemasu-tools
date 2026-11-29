// convert_pom_stitch — recombine tiled wide POM textures for viewing/editing.
// Some 640-px-wide images are stored as two POM tiles: a 512-wide (left) + a
// 128-wide (right) of the same height. This concatenates each detected pair
// horizontally into one 640×H PNG (reading the already-decoded data/converted/gfx/pom/png output).
//
// Detection (heuristic): a 512-wide POM at height H paired with the nearest
// FOLLOWING 128-wide POM at the same H, within `window` numbers, before any other
// 512-wide POM at H. Matches the known pairs (0017+0018 … 9311+9313); ignores
// standalone 128-wide icons/tiles. warning: filename-adjacency heuristic; if a
// real pair sits farther apart or in a different order, widen `window` or pair by
// DFS/TOC adjacency instead.
//
//	go run ./cmd/convert_pom_stitch [pomdir] [pngdir] [outdir]
package main

import (
	"github.com/Keropon/akemasu-tools/internal/cli"
	imasout "github.com/Keropon/akemasu-tools/pkg/out"

	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const window = 3

// outliers — POM numbers that must NEVER be treated as a tile of a stitch pair.
// 8876/8878 are both full 512×448 standalone images (not a 512+128 split);
// 9321/9322 are the 256-wide "ultraman" beta pair (different heights, not tiles).
// The heuristic already skips these, but list them so a wider window can't grab them.
var outliers = map[string]bool{"8876": true, "8878": true, "9321": true, "9322": true}

type pom struct {
	num        string
	w, h, pals int
}

func readHdr(f string) (pom, bool) {
	d, err := os.ReadFile(f)
	if err != nil || len(d) < 0x40 || string(d[0:3]) != "POM" {
		return pom{}, false
	}
	h := int(binary.LittleEndian.Uint32(d[4:]))
	w := int(binary.LittleEndian.Uint32(d[8:]))
	pc := int(binary.LittleEndian.Uint16(d[0x1A:]))
	n := strings.TrimSuffix(filepath.Base(f), ".pom")
	return pom{n, w, h, pc + 1}, true
}

// pngName returns the data/converted/gfx/pom/png filename for palette i of a pom (single-pal has no
// suffix; multi-pal is _0.._N).
func pngName(p pom, i int) string {
	if p.pals == 1 {
		return p.num + ".png"
	}
	return fmt.Sprintf("%s_%d.png", p.num, i)
}

func load(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func main() {
	cli.Usage(0, "usage: convert_pom_stitch [pomdir] [pngdir] [outdir]\n  defaults: data/extracted/gfx/pom, data/converted/gfx/pom/png, data/converted/gfx/pom/stitched")
	pomdir := imasout.Dir("gfx", "pom") // raw POMs
	if len(os.Args) > 1 {
		pomdir = os.Args[1]
	}
	pngdir := imasout.Conv("gfx", "pom", "png") // derived PNGs
	if len(os.Args) > 2 {
		pngdir = os.Args[2]
	}
	outdir := imasout.Conv("gfx", "pom", "stitched") // derived output
	if len(os.Args) > 3 {
		outdir = os.Args[3]
	}
	os.MkdirAll(outdir, 0o755)

	files, _ := filepath.Glob(filepath.Join(pomdir, "*.pom"))
	sort.Strings(files)
	var list []pom
	for _, f := range files {
		if p, ok := readHdr(f); ok {
			list = append(list, p)
		}
	}

	pairs := 0
	written := 0
	for i, L := range list {
		if L.w != 512 || outliers[L.num] {
			continue
		}
		// scan forward for a 128-wide at same height, before another 512@H
		var R *pom
		for j := i + 1; j < len(list) && j <= i+window; j++ {
			c := list[j]
			if c.w == 512 && c.h == L.h {
				break // another 512 tile at this height first → not a pair
			}
			if c.w == 128 && c.h == L.h && !outliers[c.num] {
				R = &list[j]
				break
			}
		}
		if R == nil {
			continue
		}
		pairs++
		n := L.pals
		if R.pals < n {
			n = R.pals
		}
		for p := 0; p < n; p++ {
			li, err1 := load(filepath.Join(pngdir, pngName(L, p)))
			ri, err2 := load(filepath.Join(pngdir, pngName(*R, p)))
			if err1 != nil || err2 != nil {
				fmt.Printf("  skip %s+%s pal%d: %v %v\n", L.num, R.num, p, err1, err2)
				continue
			}
			out := image.NewNRGBA(image.Rect(0, 0, L.w+R.w, L.h))
			draw.Draw(out, image.Rect(0, 0, L.w, L.h), li, image.Point{}, draw.Src)
			draw.Draw(out, image.Rect(L.w, 0, L.w+R.w, L.h), ri, image.Point{}, draw.Src)
			name := L.num + "-" + R.num
			if n > 1 {
				name += fmt.Sprintf("_%d", p)
			}
			f, _ := os.Create(filepath.Join(outdir, name+".png"))
			png.Encode(f, out)
			f.Close()
			written++
		}
	}
	fmt.Printf("stitched %d pairs -> %d PNGs in %s\n", pairs, written, outdir)
}
