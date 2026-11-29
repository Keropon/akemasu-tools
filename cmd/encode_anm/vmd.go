package main

// VMD (MikuMikuDance motion) reader: bone keys with their Bezier interpolation, and the
// IK on/off section. Morph/camera/light/shadow sections are skipped.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"

	"golang.org/x/text/encoding/japanese"
)

type VKey struct {
	F      int
	Pos    [3]float64
	Rot    Quat // MMD space (left-handed), x,y,z,w
	Interp [64]byte
}

type IKState struct {
	F  int
	On map[string]bool
}

type VMD struct {
	Bones map[string][]VKey // sorted by frame
	IK    []IKState         // sorted by frame
	Last  int               // last keyed frame (30 fps)
}

func sjis(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	s, err := japanese.ShiftJIS.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(s)
}

func ReadVMD(d []byte) (*VMD, error) {
	if len(d) < 54 || !bytes.HasPrefix(d, []byte("Vocaloid Motion Data")) {
		return nil, fmt.Errorf("not a VMD")
	}
	p := 30
	if bytes.HasPrefix(d, []byte("Vocaloid Motion Data 0002")) {
		p += 20
	} else {
		p += 10
	}
	need := func(n int) error {
		if p+n > len(d) {
			return fmt.Errorf("truncated VMD at %#x", p)
		}
		return nil
	}
	u32 := func() int { v := int(binary.LittleEndian.Uint32(d[p:])); p += 4; return v }
	f32 := func() float64 {
		v := math.Float32frombits(binary.LittleEndian.Uint32(d[p:]))
		p += 4
		return float64(v)
	}
	v := &VMD{Bones: map[string][]VKey{}}

	if err := need(4); err != nil {
		return nil, err
	}
	n := u32()
	if err := need(n * 111); err != nil {
		return nil, err
	}
	for i := 0; i < n; i++ {
		name := sjis(d[p : p+15])
		p += 15
		k := VKey{F: u32()}
		k.Pos = [3]float64{f32(), f32(), f32()}
		k.Rot = Quat{f32(), f32(), f32(), f32()}
		copy(k.Interp[:], d[p:p+64])
		p += 64
		v.Bones[name] = append(v.Bones[name], k)
		v.Last = max(v.Last, k.F)
	}
	for name, ks := range v.Bones {
		sort.SliceStable(ks, func(a, b int) bool { return ks[a].F < ks[b].F })
		v.Bones[name] = ks
	}
	// skip morph (23), camera (61), light (28), self-shadow (9); older files may end early
	for _, sz := range []int{23, 61, 28, 9} {
		if p+4 > len(d) {
			return v, nil
		}
		c := u32()
		if err := need(c * sz); err != nil {
			return nil, err
		}
		p += c * sz
	}
	if p+4 > len(d) {
		return v, nil
	}
	c := u32()
	for i := 0; i < c; i++ {
		if err := need(9); err != nil {
			return nil, err
		}
		st := IKState{F: u32(), On: map[string]bool{}}
		p++ // show flag
		m := u32()
		if err := need(m * 21); err != nil {
			return nil, err
		}
		for j := 0; j < m; j++ {
			st.On[sjis(d[p:p+20])] = d[p+20] != 0
			p += 21
		}
		v.IK = append(v.IK, st)
	}
	sort.SliceStable(v.IK, func(a, b int) bool { return v.IK[a].F < v.IK[b].F })
	return v, nil
}

// IKOn reports whether the named IK bone is enabled at frame f (default on).
func (v *VMD) IKOn(name string, f float64) bool {
	on := true
	for _, s := range v.IK {
		if float64(s.F) > f {
			break
		}
		if o, ok := s.On[name]; ok {
			on = o
		}
	}
	return on
}

// bezier evaluates an MMD interpolation curve (control points in 0..127) at x in [0,1].
func bezier(x1, y1, x2, y2 byte, x float64) float64 {
	if x1 == y1 && x2 == y2 {
		return x // linear
	}
	ax, ay, bx, by := float64(x1)/127, float64(y1)/127, float64(x2)/127, float64(y2)/127
	cub := func(a, b, t float64) float64 { s := 1 - t; return 3*s*s*t*a + 3*s*t*t*b + t*t*t }
	lo, hi := 0.0, 1.0
	for i := 0; i < 30; i++ {
		m := (lo + hi) / 2
		if cub(ax, bx, m) < x {
			lo = m
		} else {
			hi = m
		}
	}
	return cub(ay, by, (lo+hi)/2)
}

// Sample returns local position offset and rotation (MMD space) of a bone at fractional frame f.
func (v *VMD) Sample(name string, f float64) ([3]float64, Quat, bool) {
	ks := v.Bones[name]
	if len(ks) == 0 {
		return [3]float64{}, QIdent, false
	}
	i := sort.Search(len(ks), func(i int) bool { return float64(ks[i].F) > f })
	if i == 0 {
		return ks[0].Pos, ks[0].Rot.Norm(), true
	}
	if i == len(ks) {
		return ks[i-1].Pos, ks[i-1].Rot.Norm(), true
	}
	a, b := ks[i-1], ks[i]
	x := (f - float64(a.F)) / float64(b.F-a.F)
	ip := b.Interp // the curve into key b is stored on key b
	var pos [3]float64
	for c := 0; c < 3; c++ {
		t := bezier(ip[c], ip[c+4], ip[c+8], ip[c+12], x)
		pos[c] = a.Pos[c] + (b.Pos[c]-a.Pos[c])*t
	}
	t := bezier(ip[3], ip[7], ip[11], ip[15], x)
	return pos, Slerp(a.Rot.Norm(), b.Rot.Norm(), t), true
}
