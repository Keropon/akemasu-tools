// re_acc_roll: replay the ACC PRESENT random roll (FUN_003f6048 + FUN_003f5dc0)
// against the item tables in dongles/station/fs/IDLLOAD, exactly and by simulation.
// See docs/card-fields.md §8.1.
//
// Usage: go run ./cmd/re_acc_roll [-elf dongles/station/fs/IDLLOAD] [-n 10000000] [-item costume:26]
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
)

const delta = 0x1FF000 // VA - file offset for both PT_LOAD segments

var (
	elf   []byte
	count = [6]int{48, 36, 36, 24, 36, 15} // 0x65f420
	base  = [4]int{0, 48, 84, 120}         // 0x4ECE38, accessory categories
)

func i32(va int) int { return int(int32(binary.LittleEndian.Uint32(elf[va-delta:]))) }

// class / date-start of (category, index), as FUN_002ab610 / FUN_002ab678.
func class(c, i int) int {
	if c >= 4 {
		return i32(0x643C80 + 0x34*i + 0x28)
	}
	return i32(0x6417B8 + 0x40*(base[c]+i) + 0x30)
}
func dated(c, i int) bool {
	if c >= 4 {
		return i32(0x643C80+0x34*i+0x2c) != -1
	}
	return i32(0x6417B8+0x40*(base[c]+i)+0x38) != -1
}

// newlib rand(), state at reent+0xa8, 1 at boot.
type rng struct{ s uint64 }

func (r *rng) rand() int {
	r.s = r.s*0x5851F42D4C957F2D + 1
	return int(r.s>>32) & 0x7fffffff
}

type item struct{ c, i int }

// roll = FUN_003f6048 with +0xb94 == -1 (no preset rarity).
// force5 = the card check FUN_00320fc8(...) == 0 (20% chance of category 5).
func roll(r *rng, force5 bool) (item, bool) {
	r1 := r.rand()
	c := r.rand() % 6
	i := r.rand() % count[c]
	if force5 && r.rand()%100 < 20 {
		c = 5
	}
	rank := 0
	if m := r1 % 1000; m < 995 {
		rank = 2
		if m < 650 {
			rank = 3
		}
	}
	// FUN_003f5dc0: dated-item search. No shipped item is dated, so it only
	// burns 2 + 6 draws and returns 0.
	r.rand()
	r.rand()
	for k := 0; k < 6; k++ {
		r.rand()
	}
	for tries := 0; tries < 5; tries++ {
		for k := 0; k < count[c]; k++ {
			if class(c, i) == rank && !dated(c, i) {
				return item{c, i}, true
			}
			i = (i + 1) % count[c]
		}
		c = (c + 1) % 6
		i = r.rand() % count[c]
	}
	return item{}, false // assert at acce_present.cpp:0x4ab
}

// exact: same walk, enumerated over all starts with independent uniforms.
func exact(force5 bool) map[item]float64 {
	p := map[item]float64{}
	ranks := map[int]float64{3: 0.650, 2: 0.345, 0: 0.005}
	var walk func(c, tries int, w float64, rank int)
	walk = func(c, tries int, w float64, rank int) {
		if tries == 5 {
			return
		}
		for s := 0; s < count[c]; s++ {
			i, hit := s, false
			for k := 0; k < count[c]; k++ {
				if class(c, i) == rank && !dated(c, i) {
					p[item{c, i}] += w / float64(count[c])
					hit = true
					break
				}
				i = (i + 1) % count[c]
			}
			if !hit {
				walk((c+1)%6, tries+1, w/float64(count[c]), rank)
			}
		}
	}
	for rank, pr := range ranks {
		for c0 := 0; c0 < 6; c0++ {
			cw := pr / 6
			if force5 {
				walk(c0, 0, cw*0.8, rank)
				walk(5, 0, cw*0.2, rank)
			} else {
				walk(c0, 0, cw, rank)
			}
		}
	}
	return p
}

func main() {
	path := flag.String("elf", "data/dongles/station/fs/IDLLOAD", "station IDLLOAD")
	n := flag.Int("n", 10_000_000, "simulated rolls per case")
	want := flag.String("item", "costume:26", "head|body|hands|legs|costume:index")
	find := flag.Int("find", 0, "list the first N draw counts since boot that roll the target")
	list := flag.Int("class", -1, "list every item of this class with exact odds")
	flag.Parse()
	var err error
	if elf, err = os.ReadFile(*path); err != nil {
		log.Fatal(err)
	}
	if *list >= 0 { // every item of one class with its exact odds (force5=false / true)
		p0, p1 := exact(false), exact(true)
		odds := func(p map[item]float64, name string, i int) float64 {
			if name == "costume" {
				return p[item{4, i}] + p[item{5, i}]
			}
			c := map[string]int{"head": 0, "body": 1, "hands": 2, "legs": 3}[name]
			return p[item{c, i - base[c]}]
		}
		for _, sec := range []struct {
			name string
			n    int
		}{{"head", 48}, {"body", 84}, {"hands", 120}, {"legs", 144}, {"costume", 36}} {
			lo := 0
			if sec.name != "costume" {
				lo = base[map[string]int{"head": 0, "body": 1, "hands": 2, "legs": 3}[sec.name]]
			}
			for i := lo; i < sec.n; i++ {
				c, j := 4, i
				if sec.name != "costume" {
					c = map[string]int{"head": 0, "body": 1, "hands": 2, "legs": 3}[sec.name]
					j = i - base[c]
				}
				if class(c, j) == *list {
					a, b := odds(p0, sec.name, i), odds(p1, sec.name, i)
					fmt.Printf("%s:%d\t1 in %.0f\t1 in %.0f\n", sec.name, i, 1/a, 1/b)
				}
			}
		}
		return
	}
	cat, idx, _ := strings.Cut(*want, ":")
	ix, _ := strconv.Atoi(idx)
	targets := map[item]bool{}
	switch cat {
	case "costume":
		targets[item{4, ix}] = true
		if ix < count[5] {
			targets[item{5, ix}] = true
		}
	default:
		c := map[string]int{"head": 0, "body": 1, "hands": 2, "legs": 3}[cat]
		targets[item{c, ix - base[c]}] = true
	}
	if *find > 0 { // draw counts k since boot at which a roll yields the target
		s := &rng{1}
		var ks []int
		for k := 0; len(ks) < *find && k < 100_000_000; k++ {
			r := *s
			if it, ok := roll(&r, false); ok && targets[it] {
				ks = append(ks, k)
			}
			s.rand()
		}
		fmt.Println("draws-since-boot that roll the target (force5=false):", ks)
		return
	}
	fmt.Printf("target %s  class %d\n", *want, func() int {
		for t := range targets {
			return class(t.c, t.i)
		}
		return -9
	}())

	for _, force5 := range []bool{false, true} {
		pe := 0.0
		for t, v := range exact(force5) {
			if targets[t] {
				pe += v
			}
		}
		r := &rng{1}
		hits, fails := 0, 0
		for k := 0; k < *n; k++ {
			it, ok := roll(r, force5)
			if !ok {
				fails++
			} else if targets[it] {
				hits++
			}
		}
		ps := float64(hits) / float64(*n)
		fmt.Printf("force5=%v  exact %.5f%% (1 in %.0f)  sim %.5f%% (%d/%d, from boot state)  no-pick %d\n",
			force5, pe*100, 1/pe, ps*100, hits, *n, fails)
	}
}
