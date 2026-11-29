// convert_anm — decode a game .anm skeletal animation to JSON (per-bone euler keyframes),
// for use outside the model browser. Format and the verified playback conventions are in
// pkg/anm and docs/anm_format.md: rotation keys are offset-binary eulers,
// rad = (raw-0x8000)/0x8000*pi, ABSOLUTE local rotations (they replace the MDL bind
// rotation), local matrix = Rx*Ry*Rz, row-vector.
//
//	go run ./cmd/convert_anm <file.anm> [--scale=pi|2pi|deg] > out.json
//	env COMPACT=1 for unindented JSON
package main

import (
	"encoding/json"
	"fmt"
	"github.com/Keropon/akemasu-tools/internal/cli"
	"log"
	"math"
	"os"

	"github.com/Keropon/akemasu-tools/pkg/anm"
)

type Key struct {
	F int     `json:"f"`
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}
type Bone struct {
	ID    int        `json:"id"`
	Keys  []Key      `json:"keys"`
	Trans [3]float64 `json:"trans"`
	Scale [3]float64 `json:"scale"`
	// TransTrack is populated only for bones that animate their translation (the root).
	TransTrack []Key `json:"transTrack,omitempty"`
}
type Anim struct {
	File       string `json:"file"`
	FrameCount int    `json:"frameCount"`
	Scale      string `json:"scale"`
	Bones      []Bone `json:"bones"`
}

func main() {
	cli.Usage(1, "usage: convert_anm <file.anm> [--scale=pi|2pi|deg] > out.json\n  COMPACT=1 in the environment writes one line instead of indented JSON")
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: convert_anm <file.anm> [--scale=pi|2pi|deg]")
		os.Exit(1)
	}
	scaleName, scale := "pi", math.Pi
	for _, a := range os.Args[2:] {
		switch a {
		case "--scale=2pi":
			scaleName, scale = "2pi", 2*math.Pi
		case "--scale=deg":
			scaleName, scale = "deg", 180.0
		case "--scale=pi":
			scaleName, scale = "pi", math.Pi
		}
	}
	d, err := os.ReadFile(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	m, err := anm.Decode(d)
	if err != nil {
		fmt.Fprintln(os.Stderr, os.Args[1]+":", err)
		os.Exit(1)
	}
	ang := func(raw uint16) float64 { return float64(int(raw)-0x8000) / 0x8000 * scale }
	vec := func(k anm.VecKey) [3]float64 { return [3]float64{float64(k.X), float64(k.Y), float64(k.Z)} }

	a := Anim{File: os.Args[1], FrameCount: m.FC, Scale: scaleName}
	for _, blk := range m.Bones {
		b := Bone{ID: int(blk.ID)}
		for _, k := range blk.Rot {
			b.Keys = append(b.Keys, Key{int(k.F), ang(k.X), ang(k.Y), ang(k.Z)})
		}
		if len(blk.Trans) > 0 {
			b.Trans = vec(blk.Trans[0])
		}
		if len(blk.Trans) > 1 { // a real translation track, not a single constant
			for _, k := range blk.Trans {
				v := vec(k)
				b.TransTrack = append(b.TransTrack, Key{int(k.F), v[0], v[1], v[2]})
			}
		}
		if len(blk.Scale) > 0 {
			b.Scale = vec(blk.Scale[0])
		}
		a.Bones = append(a.Bones, b)
	}

	nEnd, nKeys := 0, 0
	for _, b := range a.Bones {
		nKeys += len(b.Keys)
		if len(b.Keys) > 0 && b.Keys[len(b.Keys)-1].F == m.FC {
			nEnd++
		}
	}
	fmt.Fprintf(os.Stderr, "%s: fc=%d, %d bones, %d keyframes, %d/%d end@fc, scale=%s\n",
		os.Args[1], m.FC, len(a.Bones), nKeys, nEnd, len(a.Bones), scaleName)

	enc := json.NewEncoder(os.Stdout)
	if os.Getenv("COMPACT") == "" {
		enc.SetIndent("", " ")
	}
	if err := enc.Encode(a); err != nil {
		log.Fatal(err)
	}
}
