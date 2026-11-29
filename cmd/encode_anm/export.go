package main

// export: game model + animations -> MMD (.pmx model, .vmd motions).
//
// The PMX rest pose is the pose encode_anm treats as MMD rest (retarget with an empty motion,
// FK legs): the idol's T-pose arms lowered to -armdeg, legs vertical. That makes the two
// directions inverse to each other for the body bones: anm -> vmd -> anm reproduces the
// game rotations (export_test.go).
//
// Every idol bone becomes a PMX bone. Body bones get MMD standard names; costume bones
// (hair, skirt, ribbons, fingers, ...) are named by the body part they hang from plus their
// canonical id (髪45, スカート89, 指163). A 下半身 helper is inserted under センター (the
// idol hips, id 2) so legs and skirt follow MMD's lower-body bone; IK bones and toe tips are
// appended for use with ordinary MMD motions. Exported motions are FK and switch IK off.
//
// Skinning is rigid (one bone per vertex) as in the viewer export: the model JSON carries no
// blend weights. Face expressions (BVA banks) become vertex morphs, one per bank frame.

import (
	"github.com/Keropon/akemasu-tools/pkg/anm"
	imasout "github.com/Keropon/akemasu-tools/pkg/out"

	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding/japanese"
)

type modelJSON struct {
	Bones []struct {
		P int        `json:"p"`
		R [3]float64 `json:"r"`
		T [3]float64 `json:"t"`
	} `json:"bones"`
	Groups []struct {
		Ti  int       `json:"ti"`
		Pi  int       `json:"pi"`
		Loc []float64 `json:"loc"`
		UV  []float64 `json:"uv"`
		Bi  []int     `json:"bi"`
	} `json:"groups"`
	BvaSlots []int `json:"bvaSlots"`
	Bva      map[string]struct {
		N int       `json:"n"`
		F int       `json:"f"`
		G []float64 `json:"g"`
		L []float64 `json:"l"`
		P string    `json:"p"`
		M []int     `json:"m"`
	} `json:"bva"`
}

// ---- naming ----------------------------------------------------------------------------------

func coreNames(mirror bool) map[int]string {
	L, R := "左", "右"
	if mirror {
		L, R = R, L
	}
	n := map[int]string{
		2: "センター", 4: "上半身", 5: "上半身2", 6: "首", 7: "頭",
		8: "顔", 9: "前髪", 10: "前髪2", 11: "後髪",
		36: "腰補助", 37: "上半身補助", 38: "上半身2補助", 39: "頭補助",
	}
	side := func(p string, ids []int) {
		for k, s := range []string{"肩", "腕", "腕捩", "ひじ", "手首", "手先", "ひじ補助", "足", "ひざ", "足首", "足先EX", "ひざ補助"} {
			n[ids[k]] = p + s
		}
	}
	side(L, []int{15, 16, 17, 18, 19, 28, 30, 12, 13, 14, 32, 34})
	side(R, []int{23, 24, 25, 26, 27, 29, 31, 20, 21, 22, 33, 35})
	return n
}

// boneNames names every idol bone; costume bones by their nearest named ancestor's region.
func boneNames(s *Idol, mirror bool) []string {
	core := coreNames(mirror)
	region := func(id int) string {
		switch id {
		case 7, 8, 9, 10, 11, 39:
			return "髪"
		case 19, 27, 28, 29:
			return "指"
		case 15, 16, 17, 18, 23, 24, 25, 26, 30, 31:
			return "袖"
		case 12, 13, 14, 20, 21, 22, 32, 33, 34, 35:
			return "脚"
		case 4, 5, 37, 38:
			return "胸"
		case 6:
			return "首"
		}
		return "スカート" // under the hips
	}
	names := make([]string, len(s.Bones))
	used := map[string]bool{}
	for i, b := range s.Bones {
		nm := ""
		switch {
		case i == 0:
			nm = "全ての親"
		case core[b.ID] != "":
			nm = core[b.ID]
		default:
			anc := b.Parent
			for anc > 0 && core[s.Bones[anc].ID] == "" {
				anc = s.Bones[anc].Parent
			}
			r := "スカート"
			if anc > 0 {
				r = region(s.Bones[anc].ID)
			}
			if b.ID >= 160 && b.ID <= 177 { // the finger chain (hangs off the forearm via 177)
				r = "指"
			}
			nm = fmt.Sprintf("%s%d", r, b.ID)
		}
		for k := 2; used[nm]; k++ { // duplicate ids in one model
			nm = fmt.Sprintf("%s_%d", strings.TrimSuffix(nm, fmt.Sprintf("_%d", k-1)), k)
		}
		used[nm] = true
		names[i] = nm
	}
	return names
}

// ---- rest pose -------------------------------------------------------------------------------

type rest struct {
	R []Quat // world rotation per idol bone
	P []Vec  // world position per idol bone
}

func restPose(s *Idol, armDeg float64, mirror bool) rest {
	r := NewRetarget(s, &VMD{Bones: map[string][]VKey{}}, Options{ArmDeg: armDeg, Mirror: mirror, NoIK: true, Origin: s.pos(2)})
	G, hip := r.Pose(0)
	return rest{G, worldPos(s, G, hip)}
}

// worldPos runs idol FK from world rotations with the hips at hip.
func worldPos(s *Idol, G []Quat, hip Vec) []Vec {
	P := make([]Vec, len(s.Bones))
	for i, b := range s.Bones {
		if b.Parent >= 0 && b.Parent < i {
			P[i] = P[b.Parent].Add(G[b.Parent].Rotate(b.T))
		} else {
			P[i] = b.T
		}
		if b.ID == 2 {
			P[i] = hip
		}
	}
	return P
}

// ---- PMX layout ------------------------------------------------------------------------------

// pmxBone describes one output bone; idol >= 0 means it carries an idol bone's motion.
type pmxBone struct {
	name   string
	pos    Vec // idol space, rest
	parent int // pmx index
	idol   int
	flags  uint16
	tail   int // pmx index, -1 = none
	ik     *pmxIK
}
type pmxIK struct {
	target int
	loop   int32
	limit  float32
	links  []pmxLink
}
type pmxLink struct {
	bone   int
	limit  bool
	lo, hi Vec // radians, MMD space
}

const (
	bfTail    = 0x0001
	bfRotate  = 0x0002
	bfMove    = 0x0004
	bfVisible = 0x0008
	bfControl = 0x0010
	bfIK      = 0x0020
)

type layout struct {
	bones  []pmxBone
	ofIdol []int // idol index -> pmx index
	lower  int   // 下半身
}

func buildLayout(s *Idol, rp rest, names []string, toes [2]Vec, mirror bool) *layout {
	l := &layout{ofIdol: make([]int, len(s.Bones))}
	hips := s.ByID[2]
	for i, b := range s.Bones {
		l.ofIdol[i] = len(l.bones)
		fl := uint16(bfRotate)
		if b.ID >= 28 && b.ID <= 39 { // zero-vertex helpers stay hidden
		} else {
			fl |= bfVisible | bfControl
		}
		if i == 0 || i == hips {
			fl |= bfMove | bfVisible | bfControl
		}
		l.bones = append(l.bones, pmxBone{name: names[i], pos: rp.P[i], idol: i, flags: fl, tail: -1})
		if i == hips {
			l.lower = len(l.bones)
			l.bones = append(l.bones, pmxBone{name: "下半身", pos: rp.P[i], idol: -1, flags: bfRotate | bfVisible | bfControl, tail: -1})
		}
	}
	for i, b := range s.Bones {
		pb := &l.bones[l.ofIdol[i]]
		switch {
		case b.Parent < 0 || b.Parent >= i:
			pb.parent = -1
		case b.Parent == hips && b.ID != 4:
			pb.parent = l.lower
		default:
			pb.parent = l.ofIdol[b.Parent]
		}
	}
	l.bones[l.lower].parent = l.ofIdol[hips]
	// tails: the child with the most descendants-in-line (first child) for display
	for i := range l.bones {
		for j := range l.bones {
			if l.bones[j].parent == i && l.bones[j].pos.Sub(l.bones[i].pos).Len() > 1e-3 {
				l.bones[i].tail = j
				l.bones[i].flags |= bfTail
				break
			}
		}
	}
	// IK: 足ＩＫ (ankle) + つま先ＩＫ (toe tip), per side
	core := coreNames(mirror)
	byName := map[string]int{}
	for i, b := range l.bones {
		byName[b.name] = i
	}
	for k, side := range []string{"左", "右"} {
		ank, knee, thigh := byName[side+"足首"], byName[side+"ひざ"], byName[side+"足"]
		_ = core
		tip := len(l.bones)
		toe := toes[k]
		if mirror {
			toe = toes[1-k]
		}
		l.bones = append(l.bones, pmxBone{name: side + "つま先", pos: toe, parent: ank, idol: -1, flags: bfRotate, tail: -1})
		ik := len(l.bones)
		l.bones = append(l.bones, pmxBone{name: side + "足ＩＫ", pos: l.bones[ank].pos, parent: 0, idol: -1,
			flags: bfRotate | bfMove | bfVisible | bfControl | bfIK, tail: -1,
			ik: &pmxIK{target: ank, loop: 40, limit: 2, links: []pmxLink{
				{bone: knee, limit: true, lo: Vec{-math.Pi, 0, 0}, hi: Vec{-0.008727, 0, 0}},
				{bone: thigh},
			}}})
		l.bones = append(l.bones, pmxBone{name: side + "つま先ＩＫ", pos: toe, parent: ik, idol: -1,
			flags: bfRotate | bfMove | bfVisible | bfControl | bfIK, tail: -1,
			ik: &pmxIK{target: tip, loop: 3, limit: 4, links: []pmxLink{{bone: ank}}}})
	}
	return l
}

// toeTips: the most forward foot vertex of each ankle bone, at rest (idol space).
func toeTips(s *Idol, m *modelJSON, rp rest) [2]Vec {
	var out [2]Vec
	for k, id := range []int{14, 22} {
		ai := s.ByID[id]
		best := rp.P[ai].Add(Vec{0, -rp.P[ai][1] * 0.9, 8})
		bz := math.Inf(-1)
		for _, g := range m.Groups {
			for v, b := range g.Bi {
				if b != ai {
					continue
				}
				w := rp.R[b].Rotate(Vec{g.Loc[v*3], g.Loc[v*3+1], g.Loc[v*3+2]}).Add(rp.P[b])
				if w[2] > bz {
					bz, best = w[2], w
				}
			}
		}
		best[1] = 0 // tip on the ground under the toe
		out[k] = best
	}
	return out
}

// ---- binary helpers --------------------------------------------------------------------------

type bw struct{ bytes.Buffer }

func (w *bw) put(v ...any) {
	for _, x := range v {
		binary.Write(&w.Buffer, binary.LittleEndian, x)
	}
}
func (w *bw) text(s string) { // PMX UTF-16LE text
	u := utf16.Encode([]rune(s))
	w.put(int32(len(u) * 2))
	w.put(u)
}
func (w *bw) idx(size int, v int) {
	switch size {
	case 1:
		w.put(int8(v))
	case 2:
		w.put(int16(v))
	default:
		w.put(int32(v))
	}
}
func (w *bw) vidx(size int, v int) { // vertex indices are unsigned below 4 bytes
	switch size {
	case 1:
		w.put(uint8(v))
	case 2:
		w.put(uint16(v))
	default:
		w.put(int32(v))
	}
}
func idxSize(n int) int {
	switch {
	case n < 128:
		return 1
	case n < 32768:
		return 2
	}
	return 4
}
func vidxSize(n int) int {
	switch {
	case n < 256:
		return 1
	case n < 65536:
		return 2
	}
	return 4
}

// mmd converts idol space to MMD space: z flip + scale.
func mmd(v Vec, scale float64) [3]float32 {
	return [3]float32{float32(v[0] * scale), float32(v[1] * scale), float32(-v[2] * scale)}
}
func mmdQ(q Quat) Quat { return Quat{-q.X, -q.Y, q.Z, q.W} }

func sjisName(s string, n int) ([]byte, error) {
	b, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte(s))
	if err != nil {
		return nil, err
	}
	if len(b) > n {
		return nil, fmt.Errorf("name %q is %d bytes in Shift-JIS, VMD allows %d", s, len(b), n)
	}
	out := make([]byte, n)
	copy(out, b)
	return out, nil
}

// ---- PMX writer ------------------------------------------------------------------------------

type pmxVert struct {
	pos, nrm Vec
	u, v     float64
	bone     int
}

func writePMX(path, name string, s *Idol, m *modelJSON, rp rest, l *layout, texList []int, texNames map[int]string, scale float64) (int, error) {
	// vertices: triangle soup -> deduped, smooth normals per position
	type key struct {
		px, py, pz, u, v int64
		bone             int
	}
	q := func(x float64) int64 { return int64(math.Round(x * 1e4)) }
	var verts []pmxVert
	vmap := map[key]int{}
	soup := make([][]int, len(m.Groups)) // group -> soup vertex -> pmx vertex
	nsum := map[[3]int64]Vec{}
	var mats []struct{ tex, n int }
	var faces []int
	for gi, g := range m.Groups {
		nv := len(g.Bi)
		soup[gi] = make([]int, nv)
		world := make([]Vec, nv)
		for v := 0; v < nv; v++ {
			b := g.Bi[v]
			if b < 0 || b >= len(s.Bones) {
				b = 0
			}
			world[v] = rp.R[b].Rotate(Vec{g.Loc[v*3], g.Loc[v*3+1], g.Loc[v*3+2]}).Add(rp.P[b])
			k := key{q(world[v][0]), q(world[v][1]), q(world[v][2]), q(g.UV[v*2]), q(g.UV[v*2+1]), b}
			id, ok := vmap[k]
			if !ok {
				id = len(verts)
				vmap[k] = id
				verts = append(verts, pmxVert{pos: world[v], u: g.UV[v*2], v: g.UV[v*2+1], bone: l.ofIdol[b]})
			}
			soup[gi][v] = id
		}
		for t := 0; t+2 < nv; t += 3 {
			n := world[t+1].Sub(world[t]).Cross(world[t+2].Sub(world[t]))
			for k := 0; k < 3; k++ {
				p := world[t+k]
				pk := [3]int64{q(p[0]), q(p[1]), q(p[2])}
				nsum[pk] = nsum[pk].Add(n)
			}
			// idol space is right-handed; the z flip mirrors, so reverse the winding
			faces = append(faces, soup[gi][t], soup[gi][t+2], soup[gi][t+1])
		}
		tex := -1
		if g.Ti >= 0 && g.Ti < len(texList) {
			if _, ok := texNames[texList[g.Ti]*1000+g.Pi]; ok {
				tex = texList[g.Ti]*1000 + g.Pi
			}
		}
		mats = append(mats, struct{ tex, n int }{tex, nv / 3 * 3})
	}
	for i := range verts {
		p := verts[i].pos
		verts[i].nrm = nsum[[3]int64{q(p[0]), q(p[1]), q(p[2])}].Unit()
	}

	// textures in first-use order
	var texPaths []string
	texIdx := map[int]int{}
	for _, mt := range mats {
		if _, ok := texIdx[mt.tex]; mt.tex >= 0 && !ok {
			texIdx[mt.tex] = len(texPaths)
			texPaths = append(texPaths, texNames[mt.tex])
		}
	}

	// morphs: each BVA bank frame that moves anything
	type morph struct {
		name  string
		panel uint8
		off   map[int]Vec
	}
	var morphs []morph
	seen := map[int]bool{}
	for si, slot := range m.BvaSlots {
		b, ok := m.Bva[fmt.Sprint(slot)]
		if !ok || seen[slot] {
			continue
		}
		seen[slot] = true
		pct, err := base64.StdEncoding.DecodeString(b.P)
		if err != nil || len(pct) < b.F*b.N*3 {
			continue
		}
		for f := 0; f < b.F; f++ {
			// bank 0 shapes the mouth, banks 1-8 the eyes (checked by rendering each bank)
			mo := morph{name: fmt.Sprintf("口%d", f), panel: 3, off: map[int]Vec{}}
			if si > 0 {
				mo = morph{name: fmt.Sprintf("目%d_%d", si, f), panel: 2, off: map[int]Vec{}}
			}
			for i := 0; i+2 < len(b.M); i += 3 {
				gi, vi, bi := b.M[i], b.M[i+1], b.M[i+2]*3
				if gi >= len(m.Groups) || vi >= len(m.Groups[gi].Bi) {
					continue
				}
				g := m.Groups[gi]
				var d Vec
				for c := 0; c < 3; c++ {
					d[c] = b.G[bi+c] + b.L[bi+c]*float64(pct[f*b.N*3+bi+c])/255 - g.Loc[vi*3+c]
				}
				if d.Len() < 1e-4 {
					continue
				}
				mo.off[soup[gi][vi]] = rp.R[g.Bi[vi]].Rotate(d)
			}
			if len(mo.off) > 0 {
				morphs = append(morphs, mo)
			}
		}
	}

	// あ: the widest-open mouth frame, so ordinary MMD lip-sync keys drive the mouth
	best, open := -1, 0.0
	for i, mo := range morphs {
		if mo.panel != 3 {
			continue
		}
		lo, hi := math.Inf(1), math.Inf(-1)
		for v, d := range mo.off {
			y := verts[v].pos[1] + d[1]
			lo, hi = min(lo, y), max(hi, y)
		}
		if hi-lo > open {
			best, open = i, hi-lo
		}
	}
	if best >= 0 {
		morphs = append(morphs, morph{name: "あ", panel: 3, off: morphs[best].off})
	}

	vs, ts, bs, ms := vidxSize(len(verts)), idxSize(len(texPaths)), idxSize(len(l.bones)), idxSize(len(morphs))
	w := &bw{}
	w.WriteString("PMX ")
	w.put(float32(2.0), uint8(8), uint8(0), uint8(0), uint8(vs), uint8(ts), uint8(idxSize(len(mats))), uint8(bs), uint8(ms), uint8(1))
	w.text(name)
	w.text(name)
	w.text("THE IDOLM@STER (arcade) — converted by encode_anm export")
	w.text("THE IDOLM@STER (arcade) - converted by encode_anm export")

	w.put(int32(len(verts)))
	for _, v := range verts {
		w.put(mmd(v.pos, scale), mmd(v.nrm, 1), [2]float32{float32(v.u), float32(v.v)})
		w.put(uint8(0)) // BDEF1
		w.idx(bs, v.bone)
		w.put(float32(1))
	}
	w.put(int32(len(faces)))
	for _, f := range faces {
		w.vidx(vs, f)
	}
	w.put(int32(len(texPaths)))
	for _, t := range texPaths {
		w.text(t)
	}
	w.put(int32(len(mats)))
	for i, mt := range mats {
		w.text(fmt.Sprintf("材質%d", i))
		w.text(fmt.Sprintf("mat%d", i))
		w.put([4]float32{1, 1, 1, 1}, [3]float32{0, 0, 0}, float32(5), [3]float32{0.6, 0.6, 0.6})
		w.put(uint8(0x01 | 0x02 | 0x04 | 0x08)) // double-sided, ground shadow, self-shadow map/receive
		w.put([4]float32{0, 0, 0, 1}, float32(1))
		t := -1
		if mt.tex >= 0 {
			t = texIdx[mt.tex]
		}
		w.idx(ts, t)
		w.idx(ts, -1)
		w.put(uint8(0), uint8(1), uint8(0)) // no sphere, shared toon 0
		w.text("")
		w.put(int32(mt.n))
	}

	w.put(int32(len(l.bones)))
	for _, b := range l.bones {
		w.text(b.name)
		w.text("")
		w.put(mmd(b.pos, scale))
		w.idx(bs, b.parent)
		w.put(int32(0), b.flags)
		if b.flags&bfTail != 0 {
			w.idx(bs, b.tail)
		} else {
			w.put([3]float32{0, 0, 0})
		}
		if b.ik != nil {
			w.idx(bs, b.ik.target)
			w.put(b.ik.loop, b.ik.limit, int32(len(b.ik.links)))
			for _, lk := range b.ik.links {
				w.idx(bs, lk.bone)
				if lk.limit {
					w.put(uint8(1), mmd(lk.lo, 1), mmd(lk.hi, 1))
				} else {
					w.put(uint8(0))
				}
			}
		}
	}

	w.put(int32(len(morphs)))
	for _, mo := range morphs {
		w.text(mo.name)
		w.text("")
		w.put(mo.panel, uint8(1), int32(len(mo.off)))
		for v, d := range mo.off {
			w.vidx(vs, v)
			w.put(mmd(d, scale))
		}
	}

	// display frames: Root, 表情, then bones by group
	groups := map[string][]int{}
	order := []string{"体", "髪", "スカート", "指", "その他"}
	for i, b := range l.bones {
		if i == 0 || b.flags&bfVisible == 0 {
			continue
		}
		g := "その他"
		switch {
		case b.idol >= 0 && s.Bones[b.idol].ID < 40 || b.idol < 0:
			g = "体"
		case strings.HasPrefix(b.name, "髪"):
			g = "髪"
		case strings.HasPrefix(b.name, "スカート"):
			g = "スカート"
		case strings.HasPrefix(b.name, "指"):
			g = "指"
		}
		groups[g] = append(groups[g], i)
	}
	nf := 2
	for _, g := range order {
		if len(groups[g]) > 0 {
			nf++
		}
	}
	w.put(int32(nf))
	w.text("Root")
	w.text("Root")
	w.put(uint8(1), int32(1), uint8(0))
	w.idx(bs, 0)
	w.text("表情")
	w.text("Exp")
	w.put(uint8(1), int32(len(morphs)))
	for i := range morphs {
		w.put(uint8(1))
		w.idx(ms, i)
	}
	for _, g := range order {
		if len(groups[g]) == 0 {
			continue
		}
		w.text(g)
		w.text("")
		w.put(uint8(0), int32(len(groups[g])))
		for _, i := range groups[g] {
			w.put(uint8(0))
			w.idx(bs, i)
		}
	}
	w.put(int32(0), int32(0)) // rigid bodies, joints
	return len(morphs), os.WriteFile(path, w.Bytes(), 0o644)
}

// ---- ANM -> VMD ------------------------------------------------------------------------------

// anmPose: world rotations and hips position of the idol under an ANM at frame f (the
// viewer's playback: absolute local euler, slerped; bones absent from the ANM keep bind).
func anmPose(s *Idol, byID map[int]*anm.Block, f float64) ([]Quat, Vec) {
	G := make([]Quat, len(s.Bones))
	hip := s.Bones[s.ByID[2]].T
	for i, b := range s.Bones {
		L := fromEuler(b.Rot[0], b.Rot[1], b.Rot[2])
		if blk, ok := byID[b.ID]; ok && b.ID >= 0 && len(blk.Rot) > 0 {
			L = sampleKeys(blk.Rot, f)
		}
		if b.Parent >= 0 && b.Parent < i {
			G[i] = G[b.Parent].Mul(L)
		} else {
			G[i] = L
		}
		if b.ID == 2 {
			if blk, ok := byID[2]; ok && len(blk.Trans) > 0 {
				hip = sampleVec(blk.Trans, f)
			}
		}
	}
	return G, hip
}

func sampleKeys(ks []anm.RotKey, f float64) Quat {
	q := func(k anm.RotKey) Quat { return fromEuler(anm.RadAngle(k.X), anm.RadAngle(k.Y), anm.RadAngle(k.Z)) }
	if len(ks) == 1 || f <= float64(ks[0].F) {
		return q(ks[0])
	}
	for i := 1; i < len(ks); i++ {
		if f <= float64(ks[i].F) {
			a, b := ks[i-1], ks[i]
			return Slerp(q(a), q(b), (f-float64(a.F))/float64(b.F-a.F))
		}
	}
	return q(ks[len(ks)-1])
}

func sampleVec(ks []anm.VecKey, f float64) Vec {
	v := func(k anm.VecKey) Vec { return Vec{float64(k.X), float64(k.Y), float64(k.Z)} }
	if len(ks) == 1 || f <= float64(ks[0].F) {
		return v(ks[0])
	}
	for i := 1; i < len(ks); i++ {
		if f <= float64(ks[i].F) {
			a, b := ks[i-1], ks[i]
			u := (f - float64(a.F)) / float64(b.F-a.F)
			return v(a).Add(v(b).Sub(v(a)).Mul(u))
		}
	}
	return v(ks[len(ks)-1])
}

var vmdLinear = func() (ip [64]byte) {
	for i := 0; i < 16; i++ { // x1,y1 = 20, x2,y2 = 107 on all four curves
		ip[i] = []byte{20, 20, 20, 20, 20, 20, 20, 20, 107, 107, 107, 107, 107, 107, 107, 107}[i]
	}
	for r := 1; r < 4; r++ {
		copy(ip[r*16:], ip[r:16])
	}
	return
}()

type vmdTrack struct {
	name string
	rot  []Quat // MMD space, per VMD frame
	pos  []Vec  // MMD space offsets
}

// anmToVMD samples the ANM at 30 fps (every second 60 fps frame).
func anmToVMD(s *Idol, l *layout, rp rest, a *anm.Anm, scale float64) []vmdTrack {
	byID := map[int]*anm.Block{}
	for i := range a.Bones {
		byID[int(a.Bones[i].ID)] = &a.Bones[i]
	}
	n := a.FC/2 + 1
	tr := make([]vmdTrack, len(l.bones))
	for i, b := range l.bones {
		tr[i].name = b.name
	}
	hips := s.ByID[2]
	for k := 0; k < n; k++ {
		G, hip := anmPose(s, byID, float64(2*k))
		W := make([]Quat, len(l.bones)) // world delta from rest, per pmx bone
		for i := range l.bones {
			W[i] = QIdent
		}
		for i := range s.Bones {
			W[l.ofIdol[i]] = G[i].Mul(rp.R[i].Conj()).Norm()
		}
		W[l.lower] = W[l.ofIdol[hips]]
		for i, b := range l.bones {
			if b.idol < 0 && i != l.lower {
				continue // IK bones / toe tips: unused, IK is switched off
			}
			Wp := QIdent
			if b.parent >= 0 {
				Wp = W[b.parent]
			}
			tr[i].rot = append(tr[i].rot, mmdQ(Wp.Conj().Mul(W[i]).Norm()))
			off := Vec{}
			if b.idol == hips {
				off = hip.Sub(rp.P[hips])
			}
			p := mmd(off, scale)
			tr[i].pos = append(tr[i].pos, Vec{float64(p[0]), float64(p[1]), float64(p[2])})
		}
	}
	return tr
}

func writeVMD(path, model string, tr []vmdTrack, tolDeg, tolPos float64, ikOff []string) (int, error) {
	w := &bw{}
	w.WriteString("Vocaloid Motion Data 0002")
	w.Write(make([]byte, 5))
	mn, err := sjisName(model, 20)
	if err != nil {
		mn = make([]byte, 20)
	}
	w.Write(mn)
	type key struct {
		name []byte
		f    int
		pos  Vec
		rot  Quat
	}
	var keys []key
	tol := tolDeg * math.Pi / 180
	for _, t := range tr {
		if len(t.rot) == 0 {
			continue
		}
		nm, err := sjisName(t.name, 15)
		if err != nil {
			return 0, err
		}
		n := len(t.rot)
		ok := func(a, b int) bool {
			for f := a + 1; f < b; f++ {
				u := float64(f-a) / float64(b-a)
				if QAngle(Slerp(t.rot[a], t.rot[b], u), t.rot[f]) > tol {
					return false
				}
				if t.pos[a].Add(t.pos[b].Sub(t.pos[a]).Mul(u)).Sub(t.pos[f]).Len() > tolPos {
					return false
				}
			}
			return true
		}
		a := 0
		for {
			keys = append(keys, key{nm, a, t.pos[a], t.rot[a]})
			if a == n-1 {
				break
			}
			b := a + 1
			for b+1 < n && ok(a, b+1) {
				b++
			}
			a = b
		}
	}
	w.put(uint32(len(keys)))
	for _, k := range keys {
		w.Write(k.name)
		w.put(uint32(k.f), [3]float32{float32(k.pos[0]), float32(k.pos[1]), float32(k.pos[2])},
			[4]float32{float32(k.rot.X), float32(k.rot.Y), float32(k.rot.Z), float32(k.rot.W)}, vmdLinear)
	}
	w.put(uint32(0), uint32(0), uint32(0), uint32(0)) // morph, camera, light, shadow
	w.put(uint32(1), uint32(0), uint8(1), uint32(len(ikOff)))
	for _, n := range ikOff {
		nm, err := sjisName(n, 20)
		if err != nil {
			return 0, err
		}
		w.Write(nm)
		w.put(uint8(0))
	}
	return len(keys), os.WriteFile(path, w.Bytes(), 0o644)
}

// ---- command ---------------------------------------------------------------------------------

func runExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	model := fs.String("model", "", "idol model id (required)")
	anms := fs.String("anm", "", "comma-separated game anm ids to export as .vmd (default: the model's own, from docs/model_anims.csv)")
	out := fs.String("o", "", "output dir (default data/converted/mmd/<model>)")
	viewer := fs.String("viewer", "data/converted/viewer", "viewer dir")
	anmDir := fs.String("anmdir", "data/extracted/scene/anm", "extracted game .anm dir")
	costume := fs.Int("costume", 0, "costume index (the viewer's costume list for this model)")
	scale := fs.Float64("scale", 0.125, "idol units (cm) -> MMD units (1 MMD unit = 8 cm)")
	armDeg := fs.Float64("armdeg", 37.9, "rest-pose arm angle below horizontal (must match encode_anm's for round trips)")
	mirror := fs.Bool("mirror", false, "idol's left is -X (swap 左/右 names)")
	tol := fs.Float64("tol", 0.1, "VMD key-reduction tolerance, degrees")
	fs.Parse(args)
	if *model == "" {
		fs.Usage()
		return fmt.Errorf("-model is required")
	}
	if *out == "" {
		*out = imasout.Conv("mmd", *model)
	}
	s, err := LoadIdol(*viewer, *model)
	if err != nil {
		return err
	}
	var m modelJSON
	b, err := os.ReadFile(filepath.Join(*viewer, "model_"+*model+".json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	texList, idolName, err := costumeTex(*viewer, *model, *costume)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(*out, "tex"), 0o755); err != nil {
		return err
	}
	texNames := map[int]string{}
	for _, g := range m.Groups {
		if g.Ti < 0 || g.Ti >= len(texList) {
			continue
		}
		k := texList[g.Ti]*1000 + g.Pi
		if _, done := texNames[k]; done {
			continue
		}
		fn := fmt.Sprintf("%d_%d.png", texList[g.Ti], g.Pi)
		data, err := os.ReadFile(filepath.Join(*viewer, "tex", fn))
		if err != nil {
			fmt.Fprintf(os.Stderr, "note: texture %s missing, material left untextured\n", fn)
			continue
		}
		if data, err = alphaTest(data); err != nil {
			return fmt.Errorf("%s: %v", fn, err)
		}
		if err := os.WriteFile(filepath.Join(*out, "tex", fn), data, 0o644); err != nil {
			return err
		}
		texNames[k] = "tex\\" + fn
	}

	rp := restPose(s, *armDeg, *mirror)
	names := boneNames(s, *mirror)
	l := buildLayout(s, rp, names, toeTips(s, &m, rp), *mirror)
	name := fmt.Sprintf("%s_%s", idolName, *model)
	pmxPath := filepath.Join(*out, name+".pmx")
	nm, err := writePMX(pmxPath, name, s, &m, rp, l, texList, texNames, *scale)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %s (%d bones, %d morphs)\n", pmxPath, len(l.bones), nm)

	ids := *anms
	if ids == "" {
		ids = strings.Join(modelAnims(*model), ",")
	}
	for _, id := range strings.Split(ids, ",") {
		if id == "" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(*anmDir, id+".anm"))
		if err != nil {
			return err
		}
		a, err := anm.Decode(raw)
		if err != nil {
			return fmt.Errorf("anm %s: %v", id, err)
		}
		tr := anmToVMD(s, l, rp, a, *scale)
		p := filepath.Join(*out, id+".vmd")
		nk, err := writeVMD(p, name, tr, *tol, 0.01, []string{"左足ＩＫ", "右足ＩＫ", "左つま先ＩＫ", "右つま先ＩＫ"})
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "wrote %s (%d frames @30fps, %d keys)\n", p, a.FC/2+1, nk)
	}
	return nil
}

// alphaTest bakes the game's alpha test (the viewer discards alpha < 0.4) into the texture:
// MMD alpha-blends instead, and the faint texels the game never draws show up as blotches.
func alphaTest(data []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	out := image.NewNRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A < 102 {
				c.A = 0
			}
			out.SetNRGBA(x, y, c)
		}
	}
	var w bytes.Buffer
	err = png.Encode(&w, out)
	return w.Bytes(), err
}

// costumeTex: texture list for a model's costume, and the idol's name.
func costumeTex(viewer, model string, costume int) ([]int, string, error) {
	var man struct {
		Models []struct {
			ID  string `json:"id"`
			Tex []int  `json:"tex"`
		} `json:"models"`
		Idols []struct {
			Name   string `json:"name"`
			Bodies []struct {
				Mdl      string `json:"mdl"`
				Costumes []struct {
					Tex []int `json:"tex"`
				} `json:"costumes"`
			} `json:"bodies"`
		} `json:"idols"`
	}
	b, err := os.ReadFile(filepath.Join(viewer, "manifest.json"))
	if err != nil {
		return nil, "", err
	}
	if err := json.Unmarshal(b, &man); err != nil {
		return nil, "", err
	}
	for _, id := range man.Idols {
		for _, bd := range id.Bodies {
			if bd.Mdl == model && len(bd.Costumes) > 0 {
				if costume < 0 || costume >= len(bd.Costumes) {
					return nil, "", fmt.Errorf("model %s has %d costumes", model, len(bd.Costumes))
				}
				return bd.Costumes[costume].Tex, id.Name, nil
			}
		}
	}
	for _, mm := range man.Models {
		if mm.ID == model {
			return mm.Tex, "model", nil
		}
	}
	return nil, "", fmt.Errorf("model %s not in manifest", model)
}

// modelAnims: the dance + idle anms docs/model_anims.csv lists for a model.
func modelAnims(model string) []string {
	b, err := os.ReadFile("docs/model_anims.csv")
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimSpace(line), ",")
		if len(f) == 5 && f[0] == model {
			for _, id := range []string{f[1], f[4]} {
				if !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
		}
	}
	return out
}
