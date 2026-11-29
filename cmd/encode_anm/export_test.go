package main

import (
	"github.com/Keropon/akemasu-tools/pkg/anm"

	"encoding/json"
	"math"
	"os"
	"testing"
)

func loadAnm(t *testing.T, id string) *anm.Anm {
	raw, err := os.ReadFile("../../data/extracted/scene/anm/" + id + ".anm")
	if err != nil {
		t.Skip("no anm corpus")
	}
	a, err := anm.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// anm -> vmd tracks -> replay in MMD bone space reproduces the game world rotations of every
// idol bone (hair, skirt, ... included).
func TestExportVMDReproducesANM(t *testing.T) {
	s := testIdol(t)
	a := loadAnm(t, "4912")
	rp := restPose(s, 37.9, false)
	l := buildLayout(s, rp, boneNames(s, false), [2]Vec{}, false)
	tr := anmToVMD(s, l, rp, a, 0.125)
	byID := map[int]*anm.Block{}
	for i := range a.Bones {
		byID[int(a.Bones[i].ID)] = &a.Bones[i]
	}
	worst := 0.0
	for _, k := range []int{0, 500, 1234, 2943, 3700} {
		G, _ := anmPose(s, byID, float64(2*k))
		W := make([]Quat, len(l.bones))
		for i, b := range l.bones {
			if len(tr[i].rot) == 0 {
				W[i] = QIdent
				continue
			}
			q := tr[i].rot[k]
			q = Quat{-q.X, -q.Y, q.Z, q.W} // back to idol space
			if b.parent >= 0 {
				W[i] = W[b.parent].Mul(q)
			} else {
				W[i] = q
			}
		}
		for i := range s.Bones {
			got := W[l.ofIdol[i]].Mul(rp.R[i])
			worst = max(worst, QAngle(got, G[i])*180/math.Pi)
		}
	}
	if worst > 1e-3 {
		t.Errorf("replayed VMD deviates %.4f deg from the ANM", worst)
	}
}

// anm -> vmd -> encode_anm: the body bones come back as the game had them.
func TestRoundTripANMtoVMDtoANM(t *testing.T) {
	s := testIdol(t)
	a := loadAnm(t, "4912")
	rp := restPose(s, 37.9, false)
	l := buildLayout(s, rp, boneNames(s, false), [2]Vec{}, false)
	tr := anmToVMD(s, l, rp, a, 0.125)
	v := &VMD{Bones: map[string][]VKey{}, IK: []IKState{{F: 0, On: map[string]bool{"左足ＩＫ": false, "右足ＩＫ": false}}}}
	for _, t := range tr {
		for k := range t.rot {
			v.Bones[t.name] = append(v.Bones[t.name], VKey{F: k, Rot: t.rot[k], Interp: vmdLinear})
		}
	}
	r := NewRetarget(s, v, Options{ArmDeg: 37.9, Origin: s.pos(2)})
	byID := map[int]*anm.Block{}
	for i := range a.Bones {
		byID[int(a.Bones[i].ID)] = &a.Bones[i]
	}
	worst := 0.0
	for _, k := range []int{0, 777, 2001, 3600} {
		want, _ := anmPose(s, byID, float64(2*k))
		got, _ := r.Pose(2 * k)
		for _, id := range []int{2, 4, 5, 6, 7, 12, 13, 14, 15, 16, 18, 19, 20, 21, 22, 23, 24, 26, 27} {
			i := s.ByID[id]
			if e := QAngle(got[i], want[i]) * 180 / math.Pi; e > worst {
				worst = e
			}
		}
	}
	if worst > 0.01 {
		t.Errorf("round trip deviates %.4f deg", worst)
	}
	t.Logf("anm->vmd->anm worst body-bone error %.5f deg", worst)
}

// EXPECT_OUT=file: dump expected MMD-space bone positions (as three.js MMDLoader reports them,
// i.e. z re-flipped) for the browser cross-check.
func TestDumpExpected(t *testing.T) {
	out := os.Getenv("EXPECT_OUT")
	if out == "" {
		t.Skip("set EXPECT_OUT")
	}
	s := testIdol(t)
	a := loadAnm(t, "4912")
	names := boneNames(s, false)
	byID := map[int]*anm.Block{}
	for i := range a.Bones {
		byID[int(a.Bones[i].ID)] = &a.Bones[i]
	}
	res := map[int]map[string][3]float64{}
	for _, f := range []int{0, 1000, 2400, 4000, 5886, 7000} {
		G, hip := anmPose(s, byID, float64(f))
		P := worldPos(s, G, hip)
		res[f] = map[string][3]float64{}
		for i, n := range names {
			res[f][n] = [3]float64{P[i][0] * 0.125, P[i][1] * 0.125, P[i][2] * 0.125}
		}
	}
	b, _ := json.Marshal(res)
	os.WriteFile(out, b, 0o644)
}
