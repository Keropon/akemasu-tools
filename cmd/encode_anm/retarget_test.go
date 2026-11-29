package main

import (
	"github.com/Keropon/akemasu-tools/pkg/anm"

	"math"
	"testing"
)

const viewerDir = "../../data/converted/viewer"

func testIdol(t *testing.T) *Idol {
	s, err := LoadIdol(viewerDir, "2265")
	if err != nil {
		t.Skip("viewer export not available:", err)
	}
	return s
}

// rh2lh: a right-handed (idol space) rotation as the VMD would store it.
func rh2lh(q Quat) Quat { return Quat{-q.X, -q.Y, q.Z, q.W} }

func vmdWith(keys map[string][]VKey) *VMD {
	v := &VMD{Bones: keys}
	for _, ks := range keys {
		for _, k := range ks {
			v.Last = max(v.Last, k.F)
		}
	}
	return v
}

func deg(r float64) float64 { return r * 180 / math.Pi }

func TestRestPoseIsMMDAPose(t *testing.T) {
	s := testIdol(t)
	r := NewRetarget(s, vmdWith(map[string][]VKey{}), Options{ArmDeg: 37.9, Origin: s.pos(2)})
	G, hip := r.Pose(0)
	P := worldPos(s, G, hip)
	for _, c := range []struct {
		a, b int
		want Vec
	}{
		{16, 18, Vec{math.Cos(37.9 * math.Pi / 180), -math.Sin(37.9 * math.Pi / 180), 0}},
		{24, 26, Vec{-math.Cos(37.9 * math.Pi / 180), -math.Sin(37.9 * math.Pi / 180), 0}},
		{18, 19, Vec{math.Cos(37.9 * math.Pi / 180), -math.Sin(37.9 * math.Pi / 180), 0}},
		// legs: IK on the idol's own lengths with the foot at its bind place -> bind leg
		{12, 13, s.pos(13).Sub(s.pos(12)).Unit()},
		{13, 14, s.pos(14).Sub(s.pos(13)).Unit()},
	} {
		d := P[s.ByID[c.b]].Sub(P[s.ByID[c.a]]).Unit()
		if e := deg(math.Acos(min(1, d.Dot(c.want)))); e > 0.5 {
			t.Errorf("bone %d->%d dir %v, want %v (%.2f deg off)", c.a, c.b, d, c.want, e)
		}
	}
	if hip.Sub(s.pos(2)).Len() > 1e-6 {
		t.Errorf("hips moved at rest: %v", hip)
	}
	// IK foot at rest: ankle must sit at its bind place
	if e := P[s.ByID[14]].Sub(s.pos(14)).Len(); e > 0.05 {
		t.Errorf("IK ankle %.3f off bind", e)
	}
}

// A motion survives Build -> Encode -> Decode -> slerp playback (the viewer's model).
func TestEncodedPlaybackMatchesPose(t *testing.T) {
	s := testIdol(t)
	rh := func(ax Vec, d float64) Quat { return rh2lh(QAxis(ax, d*math.Pi/180)) }
	v := vmdWith(map[string][]VKey{
		"左腕":   {{F: 0, Rot: QIdent}, {F: 30, Rot: rh(Vec{0, 0, 1}, 60)}, {F: 60, Rot: rh(Vec{0, 1, 0}, -80)}},
		"右ひじ":  {{F: 0, Rot: QIdent}, {F: 60, Rot: rh(Vec{0, 1, 0}, 120)}},
		"頭":    {{F: 0, Rot: QIdent}, {F: 45, Rot: rh(Vec{1, 1, 0}, 40)}},
		"上半身":  {{F: 0, Rot: QIdent}, {F: 60, Rot: rh(Vec{0, 1, 0}, 170)}}, // crosses +-pi in some channels
		"センター": {{F: 0}, {F: 60, Pos: [3]float64{2, -1, 3}}},
		"左足ＩＫ": {{F: 0}, {F: 60, Pos: [3]float64{0.5, 2, -1}, Rot: rh(Vec{1, 0, 0}, -30)}},
	})
	r := NewRetarget(s, v, Options{ArmDeg: 37.9, Origin: s.pos(2)})
	tr := r.Tracks(120)
	a := Build(r, &anm.Anm{}, tr, 0.25, 0.05)
	enc, err := a.Encode()
	if err != nil {
		t.Fatal(err)
	}
	dec, err := anm.Decode(enc)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int]anm.Block{}
	for _, b := range dec.Bones {
		byID[int(b.ID)] = b
	}
	worst := 0.0
	for f := 0; f <= 120; f++ {
		G, _ := r.Pose(f)
		// replay the decoded anm (viewer semantics: absolute local, slerped, bind if absent)
		W := make([]Quat, len(s.Bones))
		for i, b := range s.Bones {
			L := fromEuler(b.Rot[0], b.Rot[1], b.Rot[2])
			if blk, ok := byID[b.ID]; ok && b.ID >= 0 {
				L = sampleKeys(blk.Rot, float64(f))
			}
			if b.Parent >= 0 && b.Parent < i {
				W[i] = W[b.Parent].Mul(L)
			} else {
				W[i] = L
			}
		}
		for _, id := range []int{2, 4, 5, 7, 16, 18, 19, 24, 26, 12, 13, 14} {
			i := s.ByID[id]
			worst = max(worst, deg(QAngle(W[i], G[i])))
		}
	}
	// per-bone tol 0.25 deg accumulates down a chain of ~6 bones
	if worst > 2 {
		t.Errorf("decoded playback deviates %.2f deg from the retarget pose", worst)
	}
	t.Logf("worst world-rotation error after encode/decode: %.3f deg", worst)

	// IK: the left foot must land on the scaled IK target
	G, hip := r.Pose(120)
	P := worldPos(s, G, hip)
	want := s.pos(14).Add(hip.Sub(s.pos(2))).Add(Vec{0.5, 2, 1}.Mul(r.scale))
	if e := P[s.ByID[14]].Sub(want).Len(); e > 0.05 {
		t.Errorf("IK ankle %.3f units off target", e)
	}
}

func TestEulerRoundTrip(t *testing.T) {
	for _, e := range [][3]float64{{0.3, -1.2, 2.9}, {-3, 1.5, 0.1}, {1, 0, -2}} {
		q := fromEuler(e[0], e[1], e[2])
		x, y, z := toEuler(q)
		if a := QAngle(q, fromEuler(x, y, z)); a > 1e-9 {
			t.Errorf("%v: %g", e, a)
		}
	}
}
