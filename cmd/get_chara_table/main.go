// get_chara_table — dump the game's own character-model table out of IDLLOAD.
//
// This is the table everything else hangs off: it lists, for every one of the ten idols,
// her six models, and for each costume body the twelve texture sets that are her twelve
// costumes of that theme. It needs no savestate — which is what makes the models nobody
// has ever captured reachable.
//
// The six, in slot order — roles read off the rendered models:
//
//	0  everyday clothes        one texture set
//	1  lesson tracksuit        one texture set
//	2  costume body, names 12..23
//	3  costume body, names 0..11
//	4  costume body, names 24..35
//	5  swimsuit                one texture set
//
//	go run ./cmd/get_chara_table [IDLLOAD]
//	  -> docs/chara_models.csv     idol,slot,mdl,skel,idle,face,bva0..bva8
//	  -> docs/chara_costumes.csv   mdl,costume_index,costume_name,tex1..tex4
//
// An array of 60 structs of 0xC8C bytes at 0x5A1360, six per idol, in idol order
// haruka, iori, yayoi, azusa, chihaya, yukiho, ritsuko, makoto, ami, mami. The struct
// index IS the skeleton index of docs/skeleton_bone_maps.csv (verified: 2265 -> 2,
// 2270 -> 8, 4324 -> 50 … against the savestate-derived docs/model_textures.csv).
//
// Fields, relative to the struct start:
//
//	+0x000  u32   model id
//	+0x004  u32   idle animation
//	+0x008  u32[] performance animations, 3 per song (one per stage position)
//	+0x804  u32[9] BVA morph slots, -1 terminated   (== docs/model_bva.csv)
//	+0x8CC  u32[9] fallback morph slots, same for every model
//	+0x9D4  u32[]  this model's own POM block (face copy + 4 textures), then 21 shared
//	+0xA94  u32[]  costume table: 12 texture sets of 4, each -1 terminated, then -1.
//	                Only the three costume bodies have one; the other three models
//	                carry a single texture set and no table.
//
// The offsets above hold for the first idols but the arrays drift later in the file, so
// this walks each model's cluster instead: a costume table always opens with the model's
// own block, which is how a table is tied to its model.
//
// The costume table is in name order — its first entry is the model's own block, which
// is the first of that theme's twelve names, and the eleven that follow ascend through
// the rest. Slot 2 carries names 12..23, slot 3 carries 0..11, slot 4 carries 24..35
// (docs/costumes.md).
package main

import (
	"encoding/binary"
	"fmt"
	"github.com/Keropon/akemasu-tools/internal/cli"
	"log"
	"os"
	"strconv"
	"strings"
)

const (
	eeHi   = 0x800000
	base   = 0x5A1360 // first struct: haruka's everyday body, mdl 2264
	stride = 0xC8C
	count  = 60

	offBVA     = 0x804
	offBlock   = 0x9D4
	offCostume = 0xA94
)

// idols in table order; six models each.
var idols = []string{"haruka", "iori", "yayoi", "azusa", "chihaya",
	"yukiho", "ritsuko", "makoto", "ami", "mami"}

// groupOf maps a slot to the first of its twelve costume names. Slots 0, 1 and 5 have no
// costume table at all.
var groupOf = map[int]int{2: 12, 3: 0, 4: 24}

func main() {
	cli.Usage(0, "usage: get_chara_table [IDLLOAD]\n  writes docs/chara_models.csv and docs/chara_costumes.csv (reads docs/ui_names.csv)")
	path := "data/dongles/station/fs/IDLLOAD"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	img := loadELF(path)
	w := func(a int) int { return int(int32(binary.LittleEndian.Uint32(img[a:]))) }
	// list reads a -1 terminated run of asset ids.
	list := func(a, max int) []int {
		var out []int
		for i := 0; i < max; i++ {
			v := w(a + i*4)
			if v == -1 || v == 0 {
				break
			}
			out = append(out, v)
		}
		return out
	}
	names := costumeNames("docs/ui_names.csv")

	models := []string{"idol,slot,mdl,skel,idle,face,bva"}
	costumes := []string{"mdl,costume_index,costume_name,tex"}
	nCostume := 0
	for i := 0; i < count; i++ {
		s := base + i*stride
		mdl, idol, slot := w(s), idols[i/6], i%6
		block := list(s+offBlock, 5)
		if len(block) == 0 {
			fmt.Fprintf(os.Stderr, "entry %d (mdl %d): no texture block\n", i, mdl)
			continue
		}
		models = append(models, fmt.Sprintf("%s,%d,%d,%d,%d,%d,%s",
			idol, slot, mdl, i, w(s+4), block[0], join(list(s+offBVA, 9), " ")))

		// slots 0/1/5 wear the one texture set that ships in their own block
		grp, isCostumeBody := groupOf[slot]
		if !isCostumeBody {
			costumes = append(costumes, fmt.Sprintf("%d,,,%s", mdl, join(block[1:], " ")))
			continue
		}
		for k, a := 0, s+offCostume; k < 12; k++ {
			set := list(a, 4)
			if len(set) != 4 {
				fmt.Fprintf(os.Stderr, "mdl %d: costume %d is %d ids, not 4\n", mdl, k, len(set))
				break
			}
			costumes = append(costumes, fmt.Sprintf("%d,%d,%s,%s",
				mdl, grp+k, names[grp+k], join(set, " ")))
			nCostume++
			a += 5 * 4 // four ids and the -1
		}
	}
	write("docs/chara_models.csv", models)
	write("docs/chara_costumes.csv", costumes)
	fmt.Printf("%d models, %d costumes\n", len(models)-1, nCostume)
}

func join(v []int, sep string) string {
	var s []string
	for _, x := range v {
		s = append(s, strconv.Itoa(x))
	}
	return strings.Join(s, sep)
}

func write(path string, lines []string) {
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		log.Fatal(err)
	}
}

// costumeNames loads the 36 canonical names, index -> name.
func costumeNames(path string) map[int]string {
	out := map[int]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "warn:", err)
		return out
	}
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimSpace(ln), ",")
		if len(f) < 4 || f[0] != "costume" {
			continue
		}
		n, _ := strconv.Atoi(f[1])
		out[n] = f[3]
	}
	return out
}

func loadELF(path string) []byte {
	raw, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	if len(raw) < 0x34 || string(raw[:4]) != "\x7fELF" {
		return raw
	}
	img := make([]byte, eeHi)
	phoff := int(binary.LittleEndian.Uint32(raw[0x1c:]))
	phes := int(binary.LittleEndian.Uint16(raw[0x2a:]))
	phn := int(binary.LittleEndian.Uint16(raw[0x2c:]))
	for i := 0; i < phn; i++ {
		p := raw[phoff+i*phes:]
		if binary.LittleEndian.Uint32(p) != 1 {
			continue
		}
		off := int(binary.LittleEndian.Uint32(p[4:]))
		va := int(binary.LittleEndian.Uint32(p[8:]))
		sz := int(binary.LittleEndian.Uint32(p[16:]))
		if va+sz <= len(img) && off+sz <= len(raw) {
			copy(img[va:], raw[off:off+sz])
		}
	}
	return img
}
