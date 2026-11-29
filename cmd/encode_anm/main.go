// encode_anm — retarget an MMD motion (.vmd) onto an iM@S arcade idol and write it as a game
// .anm that replaces an existing animation slot, optionally previewing it in the three.js
// viewer and injecting it into the HDD image.
//
//	go run ./cmd/encode_anm -vmd dance.vmd -slot 4912 [-o data/converted/anm/4912.anm] [-preview 90001]
//	                       [-img idm1_mod.img] [-model 2265] [-start 0] [-fc N]
//	                       [-armdeg 37.9] [-mirror] [-noik] [-tol 0.25]
//
// The reverse direction — game model + animations to MMD .pmx/.vmd:
//
//	go run ./cmd/encode_anm export -model 2265 [-anm 4912,2415] [-costume 0] [-o data/converted/mmd/2265]
//
// Run from the repo root. Formats + conventions: anm.go, retarget.go, docs/encode_anm.md.
package main

import (
	"github.com/Keropon/akemasu-tools/pkg/anm"
	imasout "github.com/Keropon/akemasu-tools/pkg/out"

	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "export" {
		if err := runExport(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "encode_anm export:", err)
			os.Exit(1)
		}
		return
	}
	vmdPath := flag.String("vmd", "", "MMD motion (.vmd)")
	slot := flag.String("slot", "", "game anm id to replace (template: bone set, start position, length, size cap)")
	out := flag.String("o", "", "output .anm (default data/converted/anm/<slot>.anm)")
	model := flag.String("model", "", "idol model id to retarget against (default: the model seen playing -slot)")
	viewer := flag.String("viewer", "data/converted/viewer", "viewer dir (model_<id>.json, manifest.json)")
	anmDir := flag.String("anmdir", "data/extracted/scene/anm", "extracted game .anm dir")
	preview := flag.String("preview", "", "also install into the viewer under this anm id")
	img := flag.String("img", "", "HDD image to inject into (in place — use a copy)")
	start := flag.Float64("start", 0, "VMD frame (30 fps) that maps to anm frame 0")
	fc := flag.Int("fc", 0, "anm frame count, 60 fps (default: the slot's, i.e. the song length)")
	armDeg := flag.Float64("armdeg", 37.9, "MMD rest-pose arm angle below horizontal, degrees")
	mirror := flag.Bool("mirror", false, "swap left/right (if the idol's left is -X)")
	noIK := flag.Bool("noik", false, "ignore leg IK, use FK leg keys")
	tol := flag.Float64("tol", 0.25, "rotation key-reduction tolerance, degrees (raised automatically to fit the slot)")
	flag.Parse()
	if *vmdPath == "" || *slot == "" {
		flag.Usage()
		os.Exit(2)
	}
	die := func(err error) {
		if err != nil {
			fmt.Fprintln(os.Stderr, "encode_anm:", err)
			os.Exit(1)
		}
	}

	tmplPath := filepath.Join(*anmDir, *slot+".anm")
	tmplRaw, err := os.ReadFile(tmplPath)
	die(err)
	tmpl, err := anm.Decode(tmplRaw)
	die(err)
	vb, err := os.ReadFile(*vmdPath)
	die(err)
	vmd, err := ReadVMD(vb)
	die(err)
	if *model == "" {
		*model, err = modelFor(*viewer, *slot)
		die(err)
	}
	idol, err := LoadIdol(*viewer, *model)
	die(err)
	if *fc == 0 {
		*fc = tmpl.FC
	}
	if *fc < 1 || *fc > 0xFFFE {
		die(fmt.Errorf("frame count %d out of range", *fc))
	}

	// hips start where the template's do (stage position), at the model's bind height
	origin := idol.pos(2)
	for _, b := range tmpl.Bones {
		if b.ID == 2 && len(b.Trans) > 0 {
			origin[0], origin[2] = float64(b.Trans[0].X), float64(b.Trans[0].Z)
		}
	}
	r := NewRetarget(idol, vmd, Options{ArmDeg: *armDeg, Mirror: *mirror, NoIK: *noIK, Origin: origin, Start: *start})
	fmt.Fprintf(os.Stderr, "slot %s (fc %d, %d B, %d bones) <- %s (%d frames @30fps, %d bones keyed), model %s, scale %.2f\n",
		*slot, tmpl.FC, len(tmplRaw), len(tmpl.Bones), filepath.Base(*vmdPath), vmd.Last, len(vmd.Bones), *model, r.scale)
	if missing := r.Missing(); len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "note: VMD has no keys for %s (held at rest)\n", strings.Join(missing, " "))
	}
	if end := float64(*fc)/2 + *start; end > float64(vmd.Last) {
		fmt.Fprintf(os.Stderr, "note: motion ends at anm frame %d of %d; last pose is held\n", int((float64(vmd.Last)-*start)*2), *fc)
	}

	tr := r.Tracks(*fc)
	var enc []byte
	for t := *tol; ; t *= 1.5 {
		enc, err = Build(r, tmpl, tr, t, 0.05*t / *tol).Encode()
		if err == nil && len(enc) <= len(tmplRaw) {
			fmt.Fprintf(os.Stderr, "tolerance %.2f deg -> %d B (slot holds %d B)\n", t, len(enc), len(tmplRaw))
			break
		}
		if t > 10 {
			die(fmt.Errorf("cannot fit the slot even at %.1f deg tolerance (%d B > %d B); pick a bigger slot or a shorter -fc", t, len(enc), len(tmplRaw)))
		}
	}
	if *out == "" {
		*out = imasout.Conv("anm", *slot+".anm")
	}
	die(os.MkdirAll(filepath.Dir(*out), 0o755))
	die(os.WriteFile(*out, enc, 0o644))
	fmt.Fprintln(os.Stderr, "wrote", *out)

	if *preview != "" {
		die(installPreview(*viewer, *preview, enc, *fc))
		fmt.Fprintf(os.Stderr, "viewer: go run ./cmd/view_serve -> http://127.0.0.1:8765/data/converted/viewer/ , model %s, anim %s\n", *model, *preview)
	}
	if *img != "" {
		off, err := slotOffset("data/extracted/assets_manifest.csv", *slot)
		die(err)
		// inject_hdd verifies the stock bytes are in place, backs them up, then writes
		cmd := exec.Command("go", "run", "./cmd/inject_hdd", "-img", *img, "inject", off, tmplPath, *out)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		die(cmd.Run())
	}
}

// modelFor: the model observed playing this anm (viewer manifest perfs, from savestates).
func modelFor(viewer, slot string) (string, error) {
	var man struct {
		Perfs []struct {
			Chars []struct {
				Mdl string `json:"mdl"`
				Anm string `json:"anm"`
			} `json:"chars"`
		} `json:"perfs"`
	}
	b, err := os.ReadFile(filepath.Join(viewer, "manifest.json"))
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(b, &man); err != nil {
		return "", err
	}
	for _, p := range man.Perfs {
		for _, c := range p.Chars {
			if c.Anm == slot {
				return c.Mdl, nil
			}
		}
	}
	// docs/model_anims.csv: mdl,idle,group,part,anm — first model the viewer has exported
	if f, err := os.Open("docs/model_anims.csv"); err == nil {
		defer f.Close()
		rows, _ := csv.NewReader(f).ReadAll()
		for _, r := range rows {
			if len(r) == 5 && r[4] == slot {
				if _, err := LoadIdol(viewer, r[0]); err == nil {
					return r[0], nil
				}
			}
		}
	}
	return "", fmt.Errorf("no known model plays anm %s; pass -model", slot)
}

func slotOffset(manifest, id string) (string, error) {
	f, err := os.Open(manifest)
	if err != nil {
		return "", err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if r[0] == id && r[3] == "anm" {
			return strings.TrimPrefix(r[1], "0x"), nil
		}
	}
	return "", fmt.Errorf("anm %s not in %s", id, manifest)
}

// installPreview writes the anm into the viewer and lists it in manifest.anims.
func installPreview(viewer, id string, enc []byte, fc int) error {
	if err := os.WriteFile(filepath.Join(viewer, "anm", id+".anm"), enc, 0o644); err != nil {
		return err
	}
	mp := filepath.Join(viewer, "manifest.json")
	b, err := os.ReadFile(mp)
	if err != nil {
		return err
	}
	var man map[string]json.RawMessage
	if err := json.Unmarshal(b, &man); err != nil {
		return err
	}
	type anim struct {
		ID string `json:"id"`
		FC int    `json:"fc"`
	}
	var anims []anim
	json.Unmarshal(man["anims"], &anims)
	found := false
	for i := range anims {
		if anims[i].ID == id {
			anims[i].FC, found = fc, true
		}
	}
	if !found {
		anims = append(anims, anim{id, fc})
		sort.SliceStable(anims, func(a, b int) bool { return atoiOr(anims[a].ID, 0) < atoiOr(anims[b].ID, 0) })
	}
	if man["anims"], err = json.Marshal(anims); err != nil {
		return err
	}
	if b, err = json.Marshal(man); err != nil {
		return err
	}
	return os.WriteFile(mp, b, 0o644)
}
