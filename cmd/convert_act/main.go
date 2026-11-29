// convert_act — decode .act (choreography segment lists) and, when a .anm with a
// matching frame count exists, name the pairing. Format in docs/anm_format.md.
//
//	go run ./cmd/convert_act data/extracted/scene          # CSV: act,count,start,end,anmMatches
//	go run ./cmd/convert_act data/extracted/scene -ranges  # one line per segment: act,i,start,end
package main

import (
	"encoding/binary"
	"fmt"
	"github.com/Keropon/akemasu-tools/internal/cli"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// parseACT returns the segment ranges of an .act file, or nil if it is not one.
func parseACT(b []byte) [][2]int {
	if len(b) < 6 || string(b[:4]) != "ACT\x00" {
		return nil
	}
	n := int(binary.LittleEndian.Uint16(b[4:]))
	if len(b) != 6+4*n { // every one of the 97 shipped files satisfies this
		return nil
	}
	out := make([][2]int, n)
	for i := range out {
		out[i] = [2]int{
			int(binary.LittleEndian.Uint16(b[6+i*4:])),
			int(binary.LittleEndian.Uint16(b[8+i*4:])),
		}
	}
	return out
}

// anmFrames reads the frame count from the ANM float table t1 (abs offset @0x24).
func anmFrames(b []byte) (int, bool) {
	if len(b) < 0x30 || string(b[:4]) != "ANM\x00" {
		return 0, false
	}
	t1 := int(binary.LittleEndian.Uint32(b[0x24:]))
	if t1 < 0 || t1+16 > len(b) {
		return 0, false
	}
	return int(math.Float32frombits(binary.LittleEndian.Uint32(b[t1+12:]))), true
}

func main() {
	cli.Usage(1, "usage: convert_act <scene-dir> [-ranges]\n  CSV of every .act under <scene-dir>/act, paired with the .anm in <scene-dir>/anm\n  -ranges  one line per segment instead: act,i,start,end")
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: convert_act <scene dir> [-ranges]")
		os.Exit(2)
	}
	dir, ranges := os.Args[1], len(os.Args) > 2 && os.Args[2] == "-ranges"

	byFrames := map[int][]string{}
	anms, _ := filepath.Glob(filepath.Join(dir, "anm", "*.anm")) // extract_assets layout: scene/anm, scene/act
	for _, fn := range anms {
		b, err := os.ReadFile(fn)
		if err != nil {
			continue
		}
		if fc, ok := anmFrames(b); ok {
			byFrames[fc] = append(byFrames[fc], strings.TrimSuffix(filepath.Base(fn), ".anm"))
		}
	}

	acts, _ := filepath.Glob(filepath.Join(dir, "act", "*.act"))
	sort.Strings(acts)
	if ranges {
		fmt.Println("act,i,start,end")
	} else {
		fmt.Println("act,count,start,end,anmMatches")
	}
	for _, fn := range acts {
		b, err := os.ReadFile(fn)
		if err != nil {
			continue
		}
		segs := parseACT(b)
		if segs == nil {
			fmt.Fprintf(os.Stderr, "skip (not ACT or bad size): %s\n", fn)
			continue
		}
		name := strings.TrimSuffix(filepath.Base(fn), ".act")
		if ranges {
			for i, s := range segs {
				fmt.Printf("%s,%d,%d,%d\n", name, i, s[0], s[1])
			}
			continue
		}
		if len(segs) == 0 {
			fmt.Printf("%s,0,,,\n", name)
			continue
		}
		end := segs[len(segs)-1][1]
		fmt.Printf("%s,%d,%d,%d,%s\n", name, len(segs), segs[0][0], end,
			strings.Join(byFrames[end], " "))
	}
}
