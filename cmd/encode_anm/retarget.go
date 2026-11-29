package main

// Retarget a VMD onto an idol skeleton and emit ANM tracks.
//
// Spaces: everything is converted to the idol's space — right-handed, +Y up, character facing
// +Z, character's LEFT on +X (MMD's 左 side; -mirror flips that). MMD (left-handed, facing -Z)
// converts by z-negation: pos (x,y,-z), quat (-x,-y,z,w).
//
// MMD bones have identity rest orientation, so a bone's MMD world rotation W is directly the
// world-space rotation away from rest. An idol bone mapped to it gets world rotation
//
//	G = W * A * B      B = idol bind world rotation, A = rest alignment (MMD A-pose arms vs
//	                   the idol's T-pose: shortest rotation taking the idol bone's bind
//	                   direction onto the MMD rest direction)
//
// Unmapped idol bones keep their bind local rotation. Local = G_parent^-1 * G, written as the
// ANM's absolute euler. Legs under MMD IK are solved on the IDOL's own leg lengths (two-bone,
// knee toward the IK bone's forward), so feet land where the scaled MMD feet are.

import (
	"github.com/Keropon/akemasu-tools/pkg/anm"

	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
)

// ---- idol skeleton (from the viewer's model export) ------------------------------------------

type IdolBone struct {
	ID     int // canonical bone id (ANM namespace), -1 = none
	Parent int // index
	Rot    Vec // bind euler
	T      Vec // bind local translation
	B      Quat
	P      Vec // bind world rotation / position
}

type Idol struct {
	Bones []IdolBone
	ByID  map[int]int
}

func LoadIdol(viewerDir, model string) (*Idol, error) {
	var man struct {
		Models []struct {
			ID  string `json:"id"`
			Map []int  `json:"map"`
		} `json:"models"`
	}
	var mdl struct {
		Bones []struct {
			P int        `json:"p"`
			R [3]float64 `json:"r"`
			T [3]float64 `json:"t"`
		} `json:"bones"`
	}
	b, err := os.ReadFile(filepath.Join(viewerDir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &man); err != nil {
		return nil, err
	}
	var idmap []int
	for _, m := range man.Models {
		if m.ID == model {
			idmap = m.Map
		}
	}
	if idmap == nil {
		return nil, fmt.Errorf("model %s has no bone-id map in manifest", model)
	}
	if b, err = os.ReadFile(filepath.Join(viewerDir, "model_"+model+".json")); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &mdl); err != nil {
		return nil, err
	}
	s := &Idol{ByID: map[int]int{}}
	for i, mb := range mdl.Bones {
		ib := IdolBone{ID: -1, Parent: mb.P, Rot: mb.R, T: mb.T}
		if i < len(idmap) {
			ib.ID = idmap[i]
		}
		L := fromEuler(mb.R[0], mb.R[1], mb.R[2])
		if mb.P >= 0 && mb.P < i {
			pa := s.Bones[mb.P]
			ib.B = pa.B.Mul(L)
			ib.P = pa.P.Add(pa.B.Rotate(ib.T))
		} else {
			ib.B, ib.P = L, ib.T
		}
		if _, dup := s.ByID[ib.ID]; ib.ID >= 0 && !dup {
			s.ByID[ib.ID] = i
		}
		s.Bones = append(s.Bones, ib)
	}
	for _, id := range []int{2, 4, 5, 6, 7, 12, 13, 14, 20, 21, 22, 15, 16, 18, 19, 23, 24, 26, 27} {
		if _, ok := s.ByID[id]; !ok {
			return nil, fmt.Errorf("model %s lacks core bone id %d — not a standard idol skeleton", model, id)
		}
	}
	return s, nil
}

func (s *Idol) pos(id int) Vec { return s.Bones[s.ByID[id]].P }

// ---- MMD reference skeleton ------------------------------------------------------------------

// Standard MMD bone layout (MMD units, MMD's left-handed coords) of a typical ~20-unit model.
// Only rotations reach the idol, so positions matter for: arm rest direction (A-pose angle,
// -armdeg), leg proportions (root scale, IK) and pivots. Bones missing from the VMD stay at rest.
type refBone struct {
	name, parent string
	pos          Vec
}

func refSkeleton(armDeg float64) []refBone {
	sk := []refBone{
		{"全ての親", "", Vec{0, 0, 0}},
		{"センター", "全ての親", Vec{0, 8.0, 0}},
		{"グルーブ", "センター", Vec{0, 8.0, 0}},
		{"腰", "グルーブ", Vec{0, 10.8, 0}},
		{"上半身", "腰", Vec{0, 11.4, 0}},
		{"上半身2", "上半身", Vec{0, 12.6, 0}},
		{"首", "上半身2", Vec{0, 15.6, 0}},
		{"頭", "首", Vec{0, 16.4, 0}},
		{"下半身", "腰", Vec{0, 11.4, 0}},
	}
	a := armDeg * math.Pi / 180
	dir := Vec{math.Cos(a), -math.Sin(a), 0}
	for _, side := range []struct {
		pre string
		sx  float64
	}{{"左", 1}, {"右", -1}} {
		m := func(v Vec) Vec { return Vec{v[0] * side.sx, v[1], v[2]} }
		sh := Vec{1.4, 14.8, 0}
		arm := func(d float64) Vec { return m(sh.Add(dir.Mul(d))) }
		p := side.pre
		sk = append(sk,
			refBone{p + "肩", "上半身2", m(Vec{0.4, 15.0, 0})},
			refBone{p + "腕", p + "肩", m(sh)},
			refBone{p + "腕捩", p + "腕", arm(1.1)},
			refBone{p + "ひじ", p + "腕捩", arm(2.3)},
			refBone{p + "手捩", p + "ひじ", arm(3.3)},
			refBone{p + "手首", p + "手捩", arm(4.3)},
			refBone{p + "足", "下半身", m(Vec{0.9, 10.4, 0})},
			refBone{p + "ひざ", p + "足", m(Vec{0.9, 6.0, 0})},
			refBone{p + "足首", p + "ひざ", m(Vec{0.9, 1.3, 0})},
			refBone{p + "足IK親", "全ての親", m(Vec{0.9, 0, 0})},
			refBone{p + "足ＩＫ", p + "足IK親", m(Vec{0.9, 1.3, 0})},
		)
	}
	for i := range sk { // to right-handed
		sk[i].pos[2] = -sk[i].pos[2]
	}
	return sk
}

type mmdPose struct {
	W map[string]Quat
	P map[string]Vec
}

// ---- mapping ---------------------------------------------------------------------------------

// direct rotation mappings: MMD bone -> idol id, plus (MMD child, idol child) defining the bone
// direction used for rest alignment ("" = no alignment).
type mapRow struct {
	mmd, mmdChild string
	id, idChild   int
}

func mapping(mirror bool) (rows []mapRow, legs [2][3]int, legNames [2]string) {
	L, R := "左", "右"
	if mirror {
		L, R = R, L
	}
	rows = []mapRow{
		{"下半身", "", 2, -1},
		{"上半身", "", 4, -1},
		{"上半身2", "", 5, -1},
		{"首", "", 6, -1},
		{"頭", "", 7, -1},
	}
	// +X side ids (character's left by default), then -X side
	for k, side := range []string{L, R} {
		ids := [][]int{{15, 16, 18, 19}, {23, 24, 26, 27}}[k]
		rows = append(rows,
			mapRow{side + "肩", side + "腕", ids[0], ids[1]},
			mapRow{side + "腕", side + "ひじ", ids[1], ids[2]},
			mapRow{side + "ひじ", side + "手首", ids[2], ids[3]},
			mapRow{side + "手首", "", ids[3], -1}, // aligned like the forearm, see below
		)
		legNames[k] = side
	}
	legs = [2][3]int{{12, 13, 14}, {20, 21, 22}}
	return
}

// ---- retarget --------------------------------------------------------------------------------

type Options struct {
	ArmDeg float64
	Mirror bool
	NoIK   bool
	Origin Vec     // idol-space hips position at MMD rest (template's start XZ + bind height)
	Start  float64 // VMD frame mapped to anm frame 0
}

type Retarget struct {
	idol    *Idol
	vmd     *VMD
	opt     Options
	ref     []refBone
	refIdx  map[string]int
	rows    []mapRow
	align   map[int]Quat // idol id -> A
	legs    [2][3]int
	legSide [2]string
	scale   float64
}

func NewRetarget(idol *Idol, vmd *VMD, opt Options) *Retarget {
	r := &Retarget{idol: idol, vmd: vmd, opt: opt, ref: refSkeleton(opt.ArmDeg), refIdx: map[string]int{}, align: map[int]Quat{}}
	for i, b := range r.ref {
		r.refIdx[b.name] = i
	}
	r.rows, r.legs, r.legSide = mapping(opt.Mirror)
	rp := func(n string) Vec { return r.ref[r.refIdx[n]].pos }
	for _, row := range r.rows {
		if row.mmdChild == "" {
			continue
		}
		dm := rp(row.mmdChild).Sub(rp(row.mmd))
		di := idol.pos(row.idChild).Sub(idol.pos(row.id))
		if r.opt.Mirror {
			dm[0] = -dm[0]
		}
		r.align[row.id] = QBetween(di, dm)
	}
	r.align[19], r.align[27] = r.align[18], r.align[26] // hands follow the forearm alignment
	for k, side := range r.legSide {
		lg := r.legs[k]
		r.align[lg[0]] = r.legAlign(side+"足", side+"ひざ", lg[0], lg[1])
		r.align[lg[1]] = r.legAlign(side+"ひざ", side+"足首", lg[1], lg[2])
	}
	legLen := func(a, b, c Vec) float64 { return b.Sub(a).Len() + c.Sub(b).Len() }
	r.scale = legLen(idol.pos(12), idol.pos(13), idol.pos(14)) / legLen(rp("左足"), rp("左ひざ"), rp("左足首"))
	return r
}

func (r *Retarget) legAlign(a, b string, id, idc int) Quat {
	dm := r.ref[r.refIdx[b]].pos.Sub(r.ref[r.refIdx[a]].pos)
	if r.opt.Mirror {
		dm[0] = -dm[0]
	}
	return QBetween(r.idol.pos(idc).Sub(r.idol.pos(id)), dm)
}

// mmd evaluates the reference skeleton under the VMD at frame f (30 fps units), idol space.
func (r *Retarget) mmd(f float64) mmdPose {
	ps := mmdPose{W: map[string]Quat{}, P: map[string]Vec{}}
	for _, b := range r.ref {
		off, q, _ := r.vmd.Sample(b.name, f)
		q = Quat{-q.X, -q.Y, q.Z, q.W} // LH -> RH
		t := Vec{off[0], off[1], -off[2]}
		if r.opt.Mirror { // reflect across the YZ plane
			q = Quat{q.X, -q.Y, -q.Z, q.W}
			t[0] = -t[0]
		}
		pos := b.pos
		if r.opt.Mirror {
			pos[0] = -pos[0]
		}
		if b.parent == "" {
			ps.W[b.name], ps.P[b.name] = q, pos.Add(t)
			continue
		}
		pp := r.ref[r.refIdx[b.parent]].pos
		if r.opt.Mirror {
			pp[0] = -pp[0]
		}
		ps.W[b.name] = ps.W[b.parent].Mul(q)
		ps.P[b.name] = ps.P[b.parent].Add(ps.W[b.parent].Rotate(pos.Sub(pp).Add(t)))
	}
	return ps
}

// Pose returns the idol-space world rotation of every idol bone and the hips position at
// ANM frame f (60 fps).
func (r *Retarget) Pose(f int) ([]Quat, Vec) {
	fm := float64(f)/2 + r.opt.Start
	mp := r.mmd(fm)
	sk := r.idol.Bones
	G := make([]Quat, len(sk))
	P := make([]Vec, len(sk))

	// hips: origin + scaled MMD lower-body displacement from rest
	restHip := r.ref[r.refIdx["下半身"]].pos
	if r.opt.Mirror {
		restHip[0] = -restHip[0]
	}
	hip := r.opt.Origin.Add(mp.P["下半身"].Sub(restHip).Mul(r.scale))
	shift := hip.Sub(r.idol.pos(2)) // idol bind -> current, applied to IK targets too

	direct := map[int]string{}
	for _, row := range r.rows {
		direct[row.id] = row.mmd
	}
	legDone := map[int]bool{}
	for i, b := range sk {
		if legDone[i] {
			continue
		}
		var Gp Quat = QIdent
		var Pp Vec
		if b.Parent >= 0 && b.Parent < i {
			Gp, Pp = G[b.Parent], P[b.Parent]
		}
		P[i] = Pp.Add(Gp.Rotate(b.T))
		if b.ID == 2 {
			P[i] = hip
		}
		if k := r.legIndex(b.ID); k >= 0 && !r.opt.NoIK && r.vmd.IKOn(r.legSide[k]+"足ＩＫ", fm) {
			r.solveLeg(k, i, Gp, P, G, mp, shift, legDone)
			continue
		}
		if n, ok := direct[b.ID]; ok {
			A, ok := r.align[b.ID]
			if !ok {
				A = QIdent
			}
			G[i] = mp.W[n].Mul(A).Mul(b.B)
		} else if k := r.legFK(b.ID); k != "" {
			G[i] = mp.W[k].Mul(r.alignOr(b.ID)).Mul(b.B)
		} else {
			G[i] = Gp.Mul(fromEuler(b.Rot[0], b.Rot[1], b.Rot[2]))
		}
	}
	return G, hip
}

func (r *Retarget) alignOr(id int) Quat {
	if a, ok := r.align[id]; ok {
		return a
	}
	return QIdent
}

// legIndex: which leg starts at this idol id (thigh only).
func (r *Retarget) legIndex(id int) int {
	for k, lg := range r.legs {
		if id == lg[0] {
			return k
		}
	}
	return -1
}

func (r *Retarget) legFK(id int) string {
	for k, lg := range r.legs {
		for j, n := range []string{"足", "ひざ", "足首"} {
			if id == lg[j] {
				return r.legSide[k] + n
			}
		}
	}
	return ""
}

// solveLeg: two-bone IK on the idol's leg; thigh index i, whose parent world is Gp.
func (r *Retarget) solveLeg(k, i int, Gp Quat, P []Vec, G []Quat, mp mmdPose, shift Vec, done map[int]bool) {
	sk := r.idol.Bones
	lg := r.legs[k]
	iT, iK, iA := r.idol.ByID[lg[0]], r.idol.ByID[lg[1]], r.idol.ByID[lg[2]]
	ikName := r.legSide[k] + "足ＩＫ"
	restAnk := r.ref[r.refIdx[ikName]].pos
	if r.opt.Mirror {
		restAnk[0] = -restAnk[0]
	}
	target := sk[iA].P.Add(shift).Add(mp.P[ikName].Sub(restAnk).Mul(r.scale))
	H := P[i]
	l1 := sk[iK].P.Sub(sk[iT].P).Len()
	l2 := sk[iA].P.Sub(sk[iK].P).Len()
	D := target.Sub(H)
	d := min(max(D.Len(), math.Abs(l1-l2)+1e-4), l1+l2-1e-4)
	Dn := D.Unit()
	// pole: the bind knee's offset from the hip-ankle line (forward if the bind leg is
	// straight), turned with the foot. At rest this reproduces the bind leg exactly.
	h0, k0, a0 := sk[iT].P, sk[iK].P, sk[iA].P
	ax := a0.Sub(h0).Unit()
	fz := k0.Sub(h0)
	fz = fz.Sub(ax.Mul(fz.Dot(ax)))
	if fz.Len() < 1e-3 {
		fz = Vec{0, 0, 1}
	}
	fz = fz.Unit()
	fwd := mp.W[ikName].Rotate(fz)
	n := fwd.Sub(Dn.Mul(fwd.Dot(Dn)))
	if n.Len() < 1e-6 {
		n = fz
	}
	n = n.Unit()
	ca := (l1*l1 + d*d - l2*l2) / (2 * l1 * d)
	sa := math.Sqrt(max(0, 1-ca*ca))
	K := H.Add(Dn.Mul(l1 * ca)).Add(n.Mul(l1 * sa))
	A := H.Add(Dn.Mul(d))
	G[iT] = QFrame(sk[iK].P.Sub(sk[iT].P), fz, K.Sub(H), n).Mul(sk[iT].B)
	P[iT] = H
	// bones between thigh/knee/ankle in the hierarchy (twist helpers) follow by bind locals
	for j := iT + 1; j <= iA; j++ {
		b := sk[j]
		if !r.isDesc(j, iT) {
			continue
		}
		pg, pp := G[b.Parent], P[b.Parent]
		P[j] = pp.Add(pg.Rotate(b.T))
		switch j {
		case iK:
			G[j] = QFrame(sk[iA].P.Sub(sk[iK].P), fz, A.Sub(K), n).Mul(b.B)
		case iA:
			G[j] = mp.W[ikName].Mul(b.B)
		default:
			G[j] = pg.Mul(fromEuler(b.Rot[0], b.Rot[1], b.Rot[2]))
		}
		done[j] = true
	}
}

func (r *Retarget) isDesc(j, anc int) bool {
	for j >= 0 {
		if j == anc {
			return true
		}
		j = r.idol.Bones[j].Parent
	}
	return false
}

// ---- tracks + key reduction --------------------------------------------------------------------

// eulerNear picks, of the two euler triples for q, the one nearest prev (per-channel, wrapped).
func eulerNear(q Quat, prev [3]uint16) [3]uint16 {
	x, y, z := toEuler(q)
	a := [3]uint16{anm.RawAngle(x), anm.RawAngle(y), anm.RawAngle(z)}
	b := [3]uint16{anm.RawAngle(x + math.Pi), anm.RawAngle(math.Pi - y), anm.RawAngle(z + math.Pi)}
	dist := func(c [3]uint16) (s int) {
		for i := range c {
			s += abs(int(int16(c[i] - prev[i])))
		}
		return
	}
	if dist(b) < dist(a) {
		return b
	}
	return a
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func rawQuat(k [3]uint16) Quat {
	return fromEuler(anm.RadAngle(k[0]), anm.RadAngle(k[1]), anm.RadAngle(k[2]))
}

// reduceRot keeps the fewest keys such that, at every integer frame, both slerp and
// per-channel raw-euler lerp between kept keys stay within tol radians of the exact pose. The
// game's interpolator is not pinned (the viewer slerps); integer frames are exact either way
// where keys are dense, e.g. at +-pi wraps.
func reduceRot(fr [][3]uint16, tol float64) []anm.RotKey {
	n := len(fr)
	q := make([]Quat, n)
	for i := range fr {
		q[i] = rawQuat(fr[i])
	}
	ok := func(a, b int) bool {
		for f := a + 1; f < b; f++ {
			u := float64(f-a) / float64(b-a)
			if QAngle(Slerp(q[a], q[b], u), q[f]) > tol {
				return false
			}
			var e [3]float64
			for c := 0; c < 3; c++ {
				e[c] = anm.RadAngle(fr[a][c]) + (anm.RadAngle(fr[b][c])-anm.RadAngle(fr[a][c]))*u
			}
			if QAngle(fromEuler(e[0], e[1], e[2]), q[f]) > tol {
				return false
			}
		}
		return true
	}
	keys := []anm.RotKey{}
	a := 0
	const maxSpan = 240
	for a < n-1 {
		b := a + 1
		for b+1 < n && b+1-a <= maxSpan && ok(a, b+1) {
			b++
		}
		keys = append(keys, anm.RotKey{X: fr[a][0], Y: fr[a][1], Z: fr[a][2], F: uint16(a)})
		a = b
	}
	keys = append(keys, anm.RotKey{X: fr[n-1][0], Y: fr[n-1][1], Z: fr[n-1][2], F: uint16(n - 1)})
	if len(keys) == 2 && fr[0] == fr[n-1] && ok(0, n-1) { // constant -> single key at fc
		return keys[1:]
	}
	return keys
}

func reduceVec(fr []Vec, tol float64) []anm.VecKey {
	n := len(fr)
	ok := func(a, b int) bool {
		for f := a + 1; f < b; f++ {
			u := float64(f-a) / float64(b-a)
			if fr[a].Add(fr[b].Sub(fr[a]).Mul(u)).Sub(fr[f]).Len() > tol {
				return false
			}
		}
		return true
	}
	k := func(i int) anm.VecKey {
		return anm.VecKey{X: float32(fr[i][0]), Y: float32(fr[i][1]), Z: float32(fr[i][2]), F: float32(i)}
	}
	keys := []anm.VecKey{}
	a := 0
	for a < n-1 {
		b := a + 1
		for b+1 < n && b+1-a <= 240 && ok(a, b+1) {
			b++
		}
		keys = append(keys, k(a))
		a = b
	}
	return append(keys, k(n-1))
}

// Missing lists mapped MMD bones the VMD never keys (they stay at rest).
func (r *Retarget) Missing() (m []string) {
	need := []string{"センター", "下半身", "上半身"}
	for _, row := range r.rows {
		need = append(need, row.mmd)
	}
	for _, s := range r.legSide {
		need = append(need, s+"足ＩＫ", s+"足", s+"ひざ")
	}
	for _, n := range need {
		if len(r.vmd.Bones[n]) == 0 {
			m = append(m, n)
		}
	}
	return
}

// Tracks: per-frame raw local euler of every idol bone + hips position, frames 0..fc.
type Tracks struct {
	FC   int
	Rot  [][][3]uint16 // [bone][frame]
	Hips []Vec
}

func (r *Retarget) Tracks(fc int) *Tracks {
	sk := r.idol.Bones
	t := &Tracks{FC: fc, Rot: make([][][3]uint16, len(sk)), Hips: make([]Vec, fc+1)}
	prevE := make([][3]uint16, len(sk))
	for i := range prevE {
		prevE[i] = [3]uint16{0x8000, 0x8000, 0x8000}
	}
	for f := 0; f <= fc; f++ {
		G, hip := r.Pose(f)
		t.Hips[f] = hip
		for i, b := range sk {
			Gp := QIdent
			if b.Parent >= 0 && b.Parent < i {
				Gp = G[b.Parent]
			}
			e := eulerNear(Gp.Conj().Mul(G[i]).Norm(), prevE[i])
			prevE[i] = e
			t.Rot[i] = append(t.Rot[i], e)
		}
	}
	return t
}

// Build produces the ANM: template's bone set and constants, retargeted rotation tracks for every
// idol bone, and the hips translation track.
func Build(r *Retarget, tmpl *anm.Anm, tr *Tracks, tolDeg, tolPos float64) *anm.Anm {
	sk := r.idol.Bones
	fc, rot, hips := tr.FC, tr.Rot, tr.Hips
	tol := tolDeg * math.Pi / 180
	out := &anm.Anm{FC: fc, Sum: tmpl.Sum}
	seen := map[int]bool{}
	emit := func(b anm.Block) {
		for i := range b.Trans {
			b.Trans[i].F = float32(fc)
		}
		for i := range b.Scale {
			b.Scale[i].F = float32(fc)
		}
		seen[int(b.ID)] = true
		idx, ok := r.idol.ByID[int(b.ID)]
		if ok {
			b.Rot = reduceRot(rot[idx], tol)
			if b.ID == 2 {
				b.Trans = reduceVec(hips, tolPos)
			}
		} else { // not in this model: keep the template's motion, clamped to the new length
			var ks []anm.RotKey
			for _, k := range b.Rot {
				if int(k.F) < fc {
					ks = append(ks, k)
				}
			}
			last := b.Rot[len(b.Rot)-1]
			last.F = uint16(fc)
			b.Rot = append(ks, last)
		}
		out.Bones = append(out.Bones, b)
	}
	for _, b := range tmpl.Bones {
		emit(b)
	}
	// bones the template does not carry but the motion moves off their bind rotation
	for i, b := range sk {
		if b.ID < 0 || seen[b.ID] || r.idol.ByID[b.ID] != i {
			continue
		}
		bind := fromEuler(b.Rot[0], b.Rot[1], b.Rot[2])
		for _, e := range rot[i] {
			if QAngle(rawQuat(e), bind) > tol/2 {
				emit(anm.Block{ID: uint16(b.ID), Trans: []anm.VecKey{{X: float32(b.T[0]), Y: float32(b.T[1]), Z: float32(b.T[2])}}, Scale: []anm.VecKey{{X: 1, Y: 1, Z: 1}}})
				break
			}
		}
	}
	return out
}

func atoiOr(s string, d int) int {
	if v, err := strconv.Atoi(s); err == nil {
		return v
	}
	return d
}
