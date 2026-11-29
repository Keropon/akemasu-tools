// Package anm is the ANM codec — byte-exact reader/writer for the game's skeletal animation format.
// Layout (verified by round-trip over all 1471 .anm in extracted/scene/anm, see anm_test.go;
// docs/anm_format.md + docs/anm_animation_attempt.md for how the semantics were pinned):
//
//	0x00 "ANM\0" u32 1 u32 0x10 u32 innerSize            outer wrapper
//	0x10 "ANM\0" u32 innerSize u32 0 u32 1                inner header
//	0x20 u32 0x20 (stream, rel. inner) u32 t1 u32 t2 u32 t3  (t* rel. inner, 16 B apart)
//	0x30 stream:
//	     u16 0, u16 fc, u16 fc+1, u16 n
//	     n x { u16 off[6], u16 boneID }   off = 8-byte units from stream start
//	     0x2323 pad to 16
//	     per bone: span0 rot keys {u16 ex,ey,ez,frame} | span1 0x2323 pad to 16 |
//	               span2 trans {f32 x,y,z,frame} | span3 (always empty) | span4 scale {f32 x,y,z,frame}
//	t1:  04 00 ff ff ff ff ff ff + 8 x 00
//	t2:  16 x 00
//	t3:  u32 sum + 12 x 00     ("anm_sum": its check is compiled out of the shipping
//	                            build, formula unknown — carried opaquely)
//
// Rotation: offset-binary euler, rad = (raw-0x8000)/0x8000*pi; absolute local rotation that
// REPLACES the bind rotation; row-vector L = Rx*Ry*Rz. Keys are sparse: the first at frame 0,
// the last at fc; a constant channel is a single key at fc.
package anm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
)

type RotKey struct{ X, Y, Z, F uint16 }
type VecKey struct{ X, Y, Z, F float32 }

type Block struct {
	ID    uint16
	Rot   []RotKey
	Trans []VecKey
	Scale []VecKey
}

type Anm struct {
	FC    int
	Bones []Block
	Sum   uint32
}

func Decode(d []byte) (*Anm, error) {
	if len(d) < 0x40 || string(d[0:4]) != "ANM\x00" || string(d[0x10:0x14]) != "ANM\x00" {
		return nil, fmt.Errorf("not an ANM")
	}
	u16 := func(o int) uint16 { return binary.LittleEndian.Uint16(d[o:]) }
	f32 := func(o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(d[o:])) }
	s := 0x10 + int(binary.LittleEndian.Uint32(d[0x20:]))
	a := &Anm{FC: int(u16(s + 2)), Sum: binary.LittleEndian.Uint32(d[len(d)-16:])}
	n := int(u16(s + 6))
	for i := 0; i < n; i++ {
		r := s + 8 + i*14
		var off [6]int
		for k := range off {
			off[k] = s + int(u16(r+k*2))*8
		}
		if off[5] > len(d) {
			return nil, fmt.Errorf("bone %d: offsets past EOF", i)
		}
		b := Block{ID: u16(r + 12)}
		for p := off[0]; p < off[1]; p += 8 {
			b.Rot = append(b.Rot, RotKey{u16(p), u16(p + 2), u16(p + 4), u16(p + 6)})
		}
		vec := func(lo, hi int) (v []VecKey) {
			for p := lo; p < hi; p += 16 {
				v = append(v, VecKey{f32(p), f32(p + 4), f32(p + 8), f32(p + 12)})
			}
			return
		}
		b.Trans, b.Scale = vec(off[2], off[3]), vec(off[4], off[5])
		a.Bones = append(a.Bones, b)
	}
	return a, nil
}

func (a *Anm) Encode() ([]byte, error) {
	var st bytes.Buffer
	w := func(v any) { binary.Write(&st, binary.LittleEndian, v) }
	pad := func() {
		for st.Len()%16 != 0 {
			w(uint16(0x2323))
		}
	}
	n := len(a.Bones)
	w([]uint16{0, uint16(a.FC), uint16(a.FC + 1), uint16(n)})
	idx := st.Len()
	st.Write(make([]byte, n*14))
	pad()
	unit := func() (int, error) {
		u := st.Len() / 8
		if u > 0xFFFF {
			return 0, fmt.Errorf("stream exceeds 512 KB (u16 offsets in 8-byte units)")
		}
		return u, nil
	}
	for i, b := range a.Bones {
		var off [6]uint16
		mark := func(k int) error {
			u, err := unit()
			off[k] = uint16(u)
			return err
		}
		mark(0)
		w(b.Rot)
		mark(1)
		pad()
		mark(2)
		w(b.Trans)
		mark(3)
		mark(4)
		w(b.Scale)
		if err := mark(5); err != nil {
			return nil, err
		}
		rec := st.Bytes()[idx+i*14:]
		for k, v := range off {
			binary.LittleEndian.PutUint16(rec[k*2:], v)
		}
		binary.LittleEndian.PutUint16(rec[12:], b.ID)
	}
	streamEnd := 0x20 + st.Len() // relative to inner
	var out bytes.Buffer
	ow := func(v any) { binary.Write(&out, binary.LittleEndian, v) }
	innerSize := uint32(streamEnd + 48)
	out.WriteString("ANM\x00")
	ow([]uint32{1, 0x10, innerSize})
	out.WriteString("ANM\x00")
	ow([]uint32{innerSize, 0, 1, 0x20, uint32(streamEnd), uint32(streamEnd + 16), uint32(streamEnd + 32)})
	out.Write(st.Bytes())
	out.Write([]byte{4, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	out.Write(make([]byte, 24))
	ow(a.Sum)
	out.Write(make([]byte, 12))
	return out.Bytes(), nil
}

// RawAngle / RadAngle convert radians <-> the raw u16 (offset binary, pi scale).
func RawAngle(rad float64) uint16 {
	for rad >= math.Pi {
		rad -= 2 * math.Pi
	}
	for rad < -math.Pi {
		rad += 2 * math.Pi
	}
	v := math.Round(rad/math.Pi*0x8000) + 0x8000
	return uint16(min(max(v, 0), 0xFFFF))
}
func RadAngle(raw uint16) float64 { return (float64(raw) - 0x8000) / 0x8000 * math.Pi }
