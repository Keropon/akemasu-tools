// convert_mdl: decode iM@S arcade MDL (skinned model) to OBJ.
// Ported from the reference Noesis plugin readMdlArcade + readBonesArcade +
// readMeshArcade. Bind-pose bones are translation+scale (rot is a quaternion,
// identity in bind pose), so we output the posed geometry directly: positions
// (local vert * bone world matrix), UVs, triangles from tri-strips, grouped by
// material (texIdx_palIdx). Skinning weights are parsed but not yet exported.
//
//	go run ./cmd/convert_mdl <file.mdl> [out.obj]
package main

import (
	"github.com/Keropon/akemasu-tools/internal/cli"
	imasout "github.com/Keropon/akemasu-tools/pkg/out"
	"log"

	"bufio"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---- little-endian cursor matching NoeBitStream ----
type cur struct {
	b   []byte
	pos int
}

func (c *cur) seek(n int)    { c.pos += n }
func (c *cur) seekAbs(n int) { c.pos = n }
func (c *cur) tell() int     { return c.pos }
func (c *cur) u16() int      { v := int(binary.LittleEndian.Uint16(c.b[c.pos:])); c.pos += 2; return v }
func (c *cur) s16() int {
	v := int(int16(binary.LittleEndian.Uint16(c.b[c.pos:])))
	c.pos += 2
	return v
}
func (c *cur) u32() uint32 { v := binary.LittleEndian.Uint32(c.b[c.pos:]); c.pos += 4; return v }
func (c *cur) i32() int {
	v := int(int32(binary.LittleEndian.Uint32(c.b[c.pos:])))
	c.pos += 4
	return v
}
func (c *cur) f32() float32 {
	v := math.Float32frombits(binary.LittleEndian.Uint32(c.b[c.pos:]))
	c.pos += 4
	return v
}
func (c *cur) bytes(n int) []byte { v := c.b[c.pos : c.pos+n]; c.pos += n; return v }
func (c *cur) pad16() {
	for c.pos%0x10 != 0 {
		c.pos++
	}
}
func (c *cur) vec4() [4]float64 {
	return [4]float64{float64(c.f32()), float64(c.f32()), float64(c.f32()), float64(c.f32())}
}

// ---- 4x4 row-vector matrix (v_row * M) ----
type mat [16]float64

func ident() mat { return mat{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1} }

func mul(a, b mat) mat { // row-major, C = A*B
	var c mat
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			s := 0.0
			for k := 0; k < 4; k++ {
				s += a[i*4+k] * b[k*4+j]
			}
			c[i*4+j] = s
		}
	}
	return c
}

// transform row vector (x,y,z,1) * M
func xform(m mat, x, y, z float64) (float64, float64, float64) {
	return x*m[0] + y*m[4] + z*m[8] + m[12],
		x*m[1] + y*m[5] + z*m[9] + m[13],
		x*m[2] + y*m[6] + z*m[10] + m[14]
}

// rot = Euler angles in RADIANS (x=pitch, y=yaw, z=roll; w padding). Build the
// row-vector rotation matrix (v*M), order X then Y then Z, scale rows, translate.
func mul3(a, b [9]float64) [9]float64 {
	var c [9]float64
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			c[i*3+j] = a[i*3]*b[j] + a[i*3+1]*b[3+j] + a[i*3+2]*b[6+j]
		}
	}
	return c
}

func boneMatrix(rot, scl, pos [4]float64) mat {
	sx, cx := math.Sincos(rot[0])
	sy, cy := math.Sincos(rot[1])
	sz, cz := math.Sincos(rot[2])
	// row-vector elementary rotations (v*R)
	Rx := [9]float64{1, 0, 0, 0, cx, sx, 0, -sx, cx}
	Ry := [9]float64{cy, 0, -sy, 0, 1, 0, sy, 0, cy}
	Rz := [9]float64{cz, sz, 0, -sz, cz, 0, 0, 0, 1}
	R := mul3(mul3(Rx, Ry), Rz) // v * Rx * Ry * Rz (default)
	switch os.Getenv("EULER") { // ANM euler order experiment (bind pose is identity, so unconstrained by MDL)
	case "zyx":
		R = mul3(mul3(Rz, Ry), Rx)
	case "yxz":
		R = mul3(mul3(Ry, Rx), Rz)
	case "zxy":
		R = mul3(mul3(Rz, Rx), Ry)
	}
	m := ident()
	m[0], m[1], m[2] = R[0]*scl[0], R[1]*scl[0], R[2]*scl[0]
	m[4], m[5], m[6] = R[3]*scl[1], R[4]*scl[1], R[5]*scl[1]
	m[8], m[9], m[10] = R[6]*scl[2], R[7]*scl[2], R[8]*scl[2]
	m[12], m[13], m[14] = pos[0], pos[1], pos[2]
	return m
}

type vtx struct{ x, y, z float64 }

// rvtx = a mesh vertex plus its provenance, so BVA morphs (keyed by file-offset)
// can re-transform it: off = file-offset it was read from (-1 if blended/averaged),
// bone = bone index whose world matrix posed it, local = raw pre-transform pos.
type rvtx struct {
	pos   vtx
	off   int
	bone  int
	local vtx
}

type face struct {
	a, b, c int
	mat     string
}

var objOutDir string // dir for the .obj + its copied textures (derived -> converted/)

// V is emitted raw (textures use flipY=false). Verified against the savestate: flipping V
// scrambles the costume completely, so the game's V origin matches this directly.
func vOut(v float64) float64 { return v }

// texIDs maps a material's LOCAL texIdx to a POM asset id. The engine keeps this as an
// explicit per-model list, NOT a contiguous range — mdl 2265 uses [4361, 2897, 2896, 2895,
// 2894], i.e. the face texture comes from a completely different band than the costume, and
// the costume itself is listed in descending id order. Any texBase-style guess therefore
// gives every mesh the right UVs on the wrong atlas.
// Recover the list from a savestate: matching EE RAM against the POMs shows which are
// resident, then the engine's 0x40-byte texture descriptors (data pointer at +0x08) hold
// them in texIdx order. See docs/model_correlation.md.
var texIDs []int

// pomID resolves a material's texIdx to a POM asset id: the explicit list when supplied,
// otherwise the legacy contiguous texBase+texIdx.
func pomID(texBase, texIdx int) int {
	if texIdx >= 0 && texIdx < len(texIDs) {
		return texIDs[texIdx]
	}
	return texBase + texIdx
}

func main() {
	cli.Usage(1, "usage: convert_mdl <file.mdl> [out.obj|out.json|out.html]")
	path := os.Args[1]
	out := imasout.Conv("scene", "obj", strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))+".obj")
	if len(os.Args) > 2 {
		out = os.Args[2]
	}
	objOutDir = filepath.Dir(out)
	os.MkdirAll(objOutDir, 0o755)
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	c := &cur{b: data}
	if string(c.bytes(4)[:3]) != "MDL" {
		log.Fatal("not MDL")
	}
	_ = c.u32() // file_size
	_ = c.i32() // unk1
	_ = c.i32() // unk2
	boneOff := int(c.u32())
	_ = c.u32() // unkOff1
	meshOff := int(c.u32())
	_ = c.u32() // unkOff2
	boneCount := c.i32()
	_ = c.i32() // unkCount1
	meshCount := c.i32()
	_ = c.i32() // unkCount2

	// ---- bones -> world matrices ----
	c.seekAbs(boneOff)
	local := make([]mat, boneCount)
	parent := make([]int, boneCount)
	brot := make([][4]float64, boneCount) // bind rot/scl/pos kept for ANM re-posing
	bscl := make([][4]float64, boneCount)
	bpos := make([][4]float64, boneCount)
	for i := 0; i < boneCount; i++ {
		parent[i] = c.s16()
		c.seek(8)
		_ = c.s16() // dupMesh
		c.seek(0x14)
		rot := c.vec4()
		scl := c.vec4()
		pos := c.vec4()
		c.seek(0x20)
		brot[i], bscl[i], bpos[i] = rot, scl, pos
		local[i] = boneMatrix(rot, scl, pos)
	}
	world := make([]mat, boneCount)
	for i := 0; i < boneCount; i++ {
		if parent[i] >= 0 && parent[i] < i {
			world[i] = mul(local[i], world[parent[i]])
		} else {
			world[i] = local[i]
		}
	}

	// ---- meshes ----
	var verts []vtx
	var uvs [][2]float64
	var faces []face
	var vertOffs []int  // file-offset each raw vertex was read from (for BVA morph)
	var vertLocal []vtx // raw bone-local vertex (pre-transform), aligned to vertOffs
	// per-OUTPUT-vertex provenance (aligned to verts/uvs), for BVA morph baking:
	var outOff []int
	var outBone []int
	var outLocal []vtx
	emit := func(r rvtx, u [2]float64) int {
		verts = append(verts, r.pos)
		uvs = append(uvs, u)
		outOff = append(outOff, r.off)
		outBone = append(outBone, r.bone)
		outLocal = append(outLocal, r.local)
		return len(verts) // 1-based OBJ index
	}

	c.seekAbs(meshOff)
	dataOffs := make([]int, 0, meshCount)
	debug := os.Getenv("MDLDEBUG") != ""
	for mi := 0; mi < meshCount; mi++ {
		meshStart := c.tell()
		chunkSize := c.i32()
		meshBad := func() (bad bool) {
			// warning: isolate each mesh so a drifted/variant mesh (e.g. beta
			// 9320) that throws (bad count / OOB read) doesn't kill the whole
			// model — recover, then resync to the next mesh via chunkSize below,
			// yielding a partial model instead of a crash. Upgrade: decode the
			// variant mesh layout.
			defer func() {
				if recover() != nil {
					bad = true
				}
			}()
			_ = c.u32() // dataSize
			c.seek(8)
			parentMesh := c.i32()
			indexCount := c.s16()
			indexList := make([]int, indexCount)
			for a := 0; a < indexCount; a++ {
				indexList[a] = c.u16()
			}
			c.pad16()
			c.seek(0x10 * indexCount)
			dataOffs = append(dataOffs, c.tell())
			if parentMesh != -1 {
				c.seekAbs(dataOffs[parentMesh])
			}
			c.seek(0x40)
			unkVertCount := c.i32()
			c.seek(8)
			_ = c.i32() // vertCount
			c.seek(0x0C)
			_ = c.i32() // missingVerts
			w4Count := c.i32()
			w3Count := c.i32()
			c.seek(8)
			wCount := c.i32()
			unkCount := int(c.u32())
			_ = c.u32() // unk2Count
			colCount := int(c.u32())
			c.seek(8)
			unk3Count := int(c.u32())
			c.seek(4)
			faceStrips := c.i32()
			c.seek(4)
			faceTris := c.i32()
			c.seek(0x14)

			subVert1 := make([]int, indexCount)
			subVert2 := make([]int, indexCount)
			subVert3 := make([]int, indexCount)
			subVert4 := make([]int, indexCount)
			unkVert := make([]int, indexCount)
			for a := 0; a < indexCount; a++ {
				c.seek(8)
				subVert1[a] = c.i32()
				subVert2[a] = c.i32()
			}
			c.seek(0x10)
			for a := 0; a < indexCount; a++ {
				c.seek(4)
				unkVert[a] = c.i32()
				subVert3[a] = c.i32()
				subVert4[a] = c.i32()
			}
			c.seek(0x10)

			// vertex list (world space via bone matrices), order: sv1, sv4, sv3, sv2
			var vertList []rvtx
			readGroup := func(counts []int) {
				for a := 0; a < indexCount; a++ {
					bi := indexList[a]
					m := world[bi]
					for b := 0; b < counts[a]; b++ {
						off := c.tell()
						v := c.vec4()
						x, y, z := xform(m, v[0], v[1], v[2])
						vertList = append(vertList, rvtx{vtx{x, y, z}, off, bi, vtx{v[0], v[1], v[2]}})
						vertOffs = append(vertOffs, off)
						vertLocal = append(vertLocal, vtx{v[0], v[1], v[2]})
					}
				}
			}
			c.seek(0x10 * unkVertCount)
			readGroup(subVert1)
			readGroup(subVert4)
			readGroup(subVert3)
			readGroup(subVert2)
			// blended verts (averages) — keep indices aligned; positions are averages
			for a := 0; a < w4Count; a++ {
				v1, v2, v3, v4 := c.i32(), c.i32(), c.i32(), c.i32()
				vertList = append(vertList, avg(vertList, v1, v2, v3, v4))
			}
			for a := 0; a < w3Count; a++ {
				v1, v2, v3 := c.i32(), c.i32(), c.i32()
				_ = c.i32()
				vertList = append(vertList, avg(vertList, v1, v2, v3))
			}
			for a := 0; a < wCount; a++ {
				n := c.i32()
				idxs := make([]int, n)
				for b := 0; b < n; b++ {
					idxs[b] = c.i32()
				}
				vertList = append(vertList, avg(vertList, idxs...))
				c.pad16()
			}
			c.seek(0x10 * unkCount)
			for a := 0; a < colCount; a++ {
				c.seek(0x10) // 4 uint colors
			}
			c.seek(0x10 * unk3Count)
			for a := 0; a < indexCount; a++ {
				if unkVert[a] != 0 {
					for b := 0; b < unkVert[a]; b++ {
						_ = c.i32()
						_ = c.i32()
						_ = c.i32()
						flag := c.u32()
						if flag != 0 {
							c.seek(0x10)
						}
					}
				}
			}

			// face data
			if faceStrips != 0 {
				c.seek(0x0C)
				texIdx := c.i32()
				c.seek(0x30)
				prevPal := -999999
				palIdx := 0
				for a := 0; a < faceStrips; a++ {
					c.seek(8)
					faceCount := c.i32()
					if faceCount == 0 {
						texIdx = c.i32()
						c.seek(0x38)
						faceCount = c.i32()
						_ = c.s16()
						palIdx = c.s16()
					} else {
						_ = c.s16()
						palIdx = c.s16()
					}
					prevPal = palIdx
					matName := fmt.Sprintf("mat_%d_%d", texIdx, palIdx)
					var strip []int
					for b := 0; b < faceCount; b++ {
						u0 := float64(c.f32())
						u1 := float64(c.f32())
						faceIdx := c.i32()
						_ = c.u32() // unkIdx
						var p rvtx
						if faceIdx >= 0 && faceIdx < len(vertList) {
							p = vertList[faceIdx]
						}
						strip = append(strip, emit(p, [2]float64{u0, u1}))
					}
					faces = append(faces, stripToTris(strip, matName)...)
					c.pad16()
				}
				_ = prevPal
			} else if faceTris != 0 {
				c.seek(0x08 * faceTris)
				_ = c.s16()
				texIdx := c.s16()
				c.seek(0x24)
				for a := 0; a < faceTris; a++ {
					faceCount := c.s16()
					if faceCount == 0 {
						texIdx = c.s16()
						c.seek(0x24)
						faceCount = c.s16()
					}
					_ = c.u16()
					palIdx := c.s16()
					_ = c.u16()
					matName := fmt.Sprintf("mat_%d_%d", texIdx, palIdx)
					var strip []int
					for b := 0; b < faceCount; b++ {
						faceIdx := c.s16()
						_ = c.u16()
						_ = c.u32()
						u0 := float64(c.f32())
						u1 := float64(c.f32())
						var p rvtx
						if faceIdx >= 0 && faceIdx < len(vertList) {
							p = vertList[faceIdx]
						}
						strip = append(strip, emit(p, [2]float64{u0, u1}))
					}
					faces = append(faces, stripToTris(strip, matName)...)
				}
			}
			c.pad16()
			if parentMesh != -1 {
				c.seekAbs(dataOffs[mi])
			}
			// resync to the next mesh using chunkSize (robust against per-mesh drift)
			if chunkSize > 0 && meshStart+chunkSize <= len(data) {
				if debug {
					fmt.Printf("  mesh %d: start=0x%X chunk=0x%X end=0x%X drift=%d idx=%d\n",
						mi, meshStart, chunkSize, c.tell(), c.tell()-(meshStart+chunkSize), indexCount)
				}
				c.seekAbs(meshStart + chunkSize)
			}
			return false
		}()
		if meshBad && chunkSize > 0 && meshStart+chunkSize <= len(data) {
			c.seekAbs(meshStart + chunkSize)
		}
	}

	if os.Getenv("DUMPOFFS") != "" {
		w := bufio.NewWriter(os.Stdout)
		defer w.Flush()
		for i, o := range vertOffs {
			l := vertLocal[i]
			fmt.Fprintf(w, "%X %.4f %.4f %.4f\n", o, l.x, l.y, l.z)
		}
		return
	}
	// .json -> data for the gallery viewer (cmd/view_asset_browser). Groups carry
	// texIdx/palIdx rather than a filename so the viewer can swap costumes at runtime.
	if strings.HasSuffix(out, ".json") {
		pomdir := imasout.Conv("gfx", "pom", "png")
		if len(os.Args) > 3 && os.Args[3] != "" {
			pomdir = os.Args[3]
		}
		if len(os.Args) > 4 && os.Args[4] != "" {
			for _, f := range strings.Split(os.Args[4], ",") {
				var v int
				if _, err := fmt.Sscanf(strings.TrimSpace(f), "%d", &v); err == nil {
					texIDs = append(texIDs, v)
				}
			}
		}
		// arg 5: the nine BVA morph slots for this model, from docs/model_bva.csv
		var bvaIDs []int
		if len(os.Args) > 5 && os.Args[5] != "" {
			for _, f := range strings.Split(os.Args[5], ",") {
				var v int
				if _, err := fmt.Sscanf(strings.TrimSpace(f), "%d", &v); err == nil {
					bvaIDs = append(bvaIDs, v)
				}
			}
		}
		writeViewerJSON(out, pomdir, uvs, faces, outBone, outLocal, parent, brot, bscl, bpos,
			outOff, bvaIDs, "data/extracted/scene/bva")
		fmt.Printf("%s -> %s (%d verts, %d tris, %d bones)\n",
			filepath.Base(path), out, len(verts), len(faces), boneCount)
		return
	}
	if strings.HasSuffix(out, ".html") {
		pomdir, texBase := imasout.Conv("gfx", "pom", "png"), 0
		if len(os.Args) > 3 {
			pomdir = os.Args[3]
		}
		// arg 4: either a single texBase, or an explicit comma-separated texIdx->POM list
		// (e.g. "4361,2897,2896,2895,2894").
		if len(os.Args) > 4 && os.Args[4] != "" {
			for _, f := range strings.Split(os.Args[4], ",") {
				var v int
				if _, err := fmt.Sscanf(strings.TrimSpace(f), "%d", &v); err == nil {
					texIDs = append(texIDs, v)
				}
			}
			if len(texIDs) == 1 {
				texBase, texIDs = texIDs[0], nil
			}
		}
		// ANM=<file.anm> -> skeletal skinned playback (CPU skinning in JS). Bakes
		// per-frame bone world matrices; JS re-transforms each bone-local vertex.
		if anmPath := os.Getenv("ANM"); anmPath != "" {
			fc, anim, atr := loadANM(anmPath)
			// MDL bone index and ANM boneID are different namespaces; the map is baked
			// into IDLLOAD (docs/bone_id_map.md). env SKEL=<n> picks the skeleton.
			bmap := boneMap(os.Getenv("SKEL"), boneCount)
			ranim := make([]([]anmKey), boneCount)
			rtr := make([]([]anmKey), boneCount)
			nAnim := 0
			for i := 0; i < boneCount; i++ {
				if id := bmap[i]; id >= 0 {
					if ks, ok := anim[id]; ok {
						ranim[i] = ks
						nAnim++
					}
					if ts, ok := atr[id]; ok && os.Getenv("ROOTMOTION") != "0" {
						rtr[i] = ts
					}
				}
			}
			anim = map[int][]anmKey{}
			for i, ks := range ranim {
				if ks != nil {
					anim[i] = ks
				}
			}
			_ = nAnim
			writeSkinnedHTML(out, uvs, faces, pomdir, texBase, outBone, outLocal,
				parent, brot, bscl, bpos, fc, anim, rtr)
			fmt.Printf("%s + %s: %d bones, fc=%d, %d animated -> %s  (%d verts, %d tris, JS-skinned)\n",
				filepath.Base(path), filepath.Base(anmPath), boneCount, fc, len(anim), out, len(verts), len(faces))
			return
		}
		bvaPath := os.Getenv("BVA") // optional BVA morph animation
		writeHTML(out, verts, uvs, faces, pomdir, texBase,
			prov{outOff, outBone, outLocal, world}, bvaPath)
	} else {
		// optional: bake one BVA morph frame into positions (for headless checks)
		if bva := os.Getenv("BVA"); bva != "" {
			frame := 0
			fmt.Sscanf(os.Getenv("FRAME"), "%d", &frame)
			offMap, g, l, pct := loadBVA(bva)
			if frame >= 0 && frame < len(pct) {
				for k := range verts {
					if bi, ok := offMap[outOff[k]]; ok {
						o := bi * 3
						lx := g[bi].x + l[bi].x*float64(pct[frame][o])/255
						ly := g[bi].y + l[bi].y*float64(pct[frame][o+1])/255
						lz := g[bi].z + l[bi].z*float64(pct[frame][o+2])/255
						x, y, z := xform(world[outBone[k]], lx, ly, lz)
						verts[k] = vtx{x, y, z}
					}
				}
			}
		}
		writeOBJ(out, verts, uvs, faces)
	}
	fmt.Printf("%s: %d bones, %d meshes -> %s  (%d verts, %d tris)\n",
		filepath.Base(path), boneCount, meshCount, out, len(verts), len(faces))
}

// copy the decoded PNG for material texIdx_palIdx (POM = texBase+texIdx, palette
// palIdx) to <outdir>/tex_<texIdx>_<palIdx>.png so the viewer loads the exact
// palette a strip uses (models recolor one texture via per-strip palIdx).
func copyTex(outdir, pomdir string, texBase, texIdx, palIdx int) {
	dst := filepath.Join(outdir, fmt.Sprintf("tex_%d_%d.png", texIdx, palIdx))
	if _, err := os.Stat(dst); err == nil {
		return // already have it (keep any user-swapped file)
	}
	n := pomID(texBase, texIdx)
	for _, c := range []string{
		fmt.Sprintf("%04d_%d.png", n, palIdx), // exact palette
		fmt.Sprintf("%04d.png", n),            // single-palette POM
		fmt.Sprintf("%04d_0.png", n),          // fallback
	} {
		if b, err := os.ReadFile(filepath.Join(pomdir, c)); err == nil {
			os.WriteFile(dst, b, 0o644)
			return
		}
	}
}

// prov = per-output-vertex provenance + bone world matrices, for morph baking.
type prov struct {
	off   []int
	bone  []int
	local []vtx
	world []mat
}

func writeHTML(path string, verts []vtx, uvs [][2]float64, faces []face, pomdir string, texBase int, pv prov, bvaPath string) {
	// optional BVA morph: fileOffset -> bvaVertIdx, base globals/locals, frame pcts
	var offMap map[int]int
	var bvGlobal, bvLocal []vtx
	var bvPct [][]byte // [frame][vertIdx*3]
	if bvaPath != "" {
		offMap, bvGlobal, bvLocal, bvPct = loadBVA(bvaPath)
	}
	// output vertex k morphs if its source offset is in offMap
	movingBV := map[int]int{} // k -> bvaVertIdx
	if offMap != nil {
		for k, o := range pv.off {
			if bi, ok := offMap[o]; ok {
				movingBV[k] = bi
			}
		}
	}

	// group faces by material
	groups := map[string][]face{}
	var order []string
	for _, f := range faces {
		if _, ok := groups[f.mat]; !ok {
			order = append(order, f.mat)
		}
		groups[f.mat] = append(groups[f.mat], f)
	}
	sort.Strings(order)
	var sb strings.Builder
	sb.WriteString("const GROUPS=[\n")
	// morph location table: for each moving output vertex k, where it landed in
	// the flattened per-group position buffers: k -> [[groupIdx, cornerFloatIdx],...]
	locs := map[int][][2]int{}
	for gi, mat := range order {
		fs := groups[mat]
		var pos, uv strings.Builder
		corner := 0
		for _, f := range fs {
			for _, vi := range []int{f.a, f.b, f.c} {
				k := vi - 1
				p := verts[k]
				u := uvs[k]
				fmt.Fprintf(&pos, "%.4f,%.4f,%.4f,", p.x, p.y, p.z)
				fmt.Fprintf(&uv, "%.5f,%.5f,", u[0], vOut(u[1]))
				if _, ok := movingBV[k]; ok {
					locs[k] = append(locs[k], [2]int{gi, corner * 3})
				}
				corner++
			}
		}
		var ti, pi int
		fmt.Sscanf(mat, "mat_%d_%d", &ti, &pi)
		// external texture file (relative) so the user can swap PNGs; ImageLoader
		// uses an <img> element, so relative paths load even from file://.
		copyTex(objOutDir, pomdir, texBase, ti, pi)
		texFile := fmt.Sprintf("tex_%d_%d.png", ti, pi)
		fmt.Fprintf(&sb, "{name:%q,tex:%q,pos:[%s],uv:[%s]},\n", mat, texFile, pos.String(), uv.String())
	}
	sb.WriteString("];\n")

	// MOVING[]: per moving vertex, its buffer locations + per-frame world positions.
	sb.WriteString("const NFRAMES=")
	fmt.Fprintf(&sb, "%d;\nconst MOVING=[\n", len(bvPct))
	for k, ll := range locs {
		bi := movingBV[k]
		var locJS strings.Builder
		for _, l := range ll {
			fmt.Fprintf(&locJS, "[%d,%d],", l[0], l[1])
		}
		var frJS strings.Builder
		for f := 0; f < len(bvPct); f++ {
			o := bi * 3
			px := float64(bvPct[f][o]) / 255
			py := float64(bvPct[f][o+1]) / 255
			pz := float64(bvPct[f][o+2]) / 255
			lx := bvGlobal[bi].x + bvLocal[bi].x*px
			ly := bvGlobal[bi].y + bvLocal[bi].y*py
			lz := bvGlobal[bi].z + bvLocal[bi].z*pz
			wx, wy, wz := xform(pv.world[pv.bone[k]], lx, ly, lz)
			fmt.Fprintf(&frJS, "%.4f,%.4f,%.4f,", wx, wy, wz)
		}
		fmt.Fprintf(&sb, "{loc:[%s],fr:[%s]},\n", locJS.String(), frJS.String())
	}
	sb.WriteString("];\n")

	// import map: offline (inline three.js as data-URI modules) if third_party/three
	// exists, else fall back to the unpkg CDN.
	importmap := cdnImportMap
	three, e1 := os.ReadFile("third_party/three/three.module.js")
	orbit, e2 := os.ReadFile("third_party/three/OrbitControls.js")
	if e1 == nil && e2 == nil {
		tURI := "data:text/javascript;base64," + base64.StdEncoding.EncodeToString(three)
		oURI := "data:text/javascript;base64," + base64.StdEncoding.EncodeToString(orbit)
		importmap = fmt.Sprintf(`<script type="importmap">{"imports":{"three":%q,"three/addons/controls/OrbitControls.js":%q}}</script>`, tURI, oURI)
	}
	html := strings.Replace(htmlTemplate, "/*DATA*/", sb.String(), 1)
	html = strings.Replace(html, "/*IMPORTMAP*/", importmap, 1)
	os.WriteFile(path, []byte(html), 0o644)
}

// loadBVA parses a BVA morph file: offset->bvaVertIdx map, base global/local
// verts (bone-local), and per-frame ubyte percents [frame][vertIdx*3].
func loadBVA(path string) (map[int]int, []vtx, []vtx, [][]byte) {
	d, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	u := func(o int) int { return int(binary.LittleEndian.Uint32(d[o:])) }
	ff := func(o int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(d[o:]))) }
	mdlOff, vertOff := u(0x14), u(0x18)
	morphCount, vertCount := u(0x20), u(0x24)
	// offset -> bvaVert index
	offMap := map[int]int{}
	q := mdlOff
	for i := 0; i < vertCount; i++ {
		cnt := u(q)
		q += 4
		for a := 0; a < cnt; a++ {
			offMap[u(q)] = i
			q += 4
		}
	}
	// base verts
	global := make([]vtx, vertCount)
	local := make([]vtx, vertCount)
	p := vertOff
	for i := 0; i < vertCount; i++ {
		global[i] = vtx{ff(p), ff(p + 4), ff(p + 8)}
		local[i] = vtx{ff(p + 16), ff(p + 20), ff(p + 24)}
		p += 0x20
	}
	// frames
	fp := vertOff + vertCount*0x20
	frames := make([][]byte, morphCount)
	for f := 0; f < morphCount; f++ {
		frames[f] = d[fp+f*vertCount*3 : fp+(f+1)*vertCount*3]
	}
	return offMap, global, local, frames
}

// ---------- ANM skeletal animation (skinned playback) ----------

type anmKey struct {
	f       int
	x, y, z float64
	off     int // raw byte offset in file (debug)
}

// loadANM decodes the .anm with the corrected index semantics (docs/anm_animation_attempt.md
// "SOLVED"): the index is [id_0][offs_0(6)] ... [id_N][offs_N(6)] [id_N+1] and block i is
// labelled by id_{i+1}. offs are 8-byte units from the stream start delimiting 5 sub-arrays:
// span0 rotation keys, span1 sentinel, span2 translation (constant, or a track for the root).
// Returns fc, boneID -> rotation keys, boneID -> translation track.
func loadANM(path string) (int, map[int][]anmKey, map[int][]anmKey) {
	d, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	scale := math.Pi
	switch os.Getenv("ANMSCALE") {
	case "2pi":
		scale = 2 * math.Pi
	case "deg":
		scale = 180
	}
	u16 := func(o int) int { return int(binary.LittleEndian.Uint16(d[o:])) }
	u32 := func(o int) int { return int(binary.LittleEndian.Uint32(d[o:])) }
	f32 := func(o int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(d[o:]))) }
	ang := func(raw int) float64 { return float64(raw-0x8000) / 0x8000 * scale }
	inner := u32(0x08)
	streamOff := inner + u32(inner+0x10)
	fc := u16(streamOff + 2)

	var offs [][6]int
	prev := -1
	for i := 0; ; i++ {
		o := streamOff + 6 + i*14
		if o+14 > len(d) {
			break
		}
		var r [6]int
		for k := 0; k < 6; k++ {
			r[k] = u16(o + 2 + k*2)
		}
		if i > 0 && r[0] != prev {
			break
		}
		prev = r[5]
		offs = append(offs, r)
	}

	// unwrap each euler channel so it is continuous: angles are stored in [-pi,pi], so a
	// bone resting near +-pi wraps (+179 -> -180) and a naive lerp jumps ~360deg the wrong
	// way. sin/cos are periodic so any magnitude is fine.
	unwrap := func(ks []anmKey) {
		adj := func(cur, prev float64) float64 {
			for cur-prev > math.Pi {
				cur -= 2 * math.Pi
			}
			for prev-cur > math.Pi {
				cur += 2 * math.Pi
			}
			return cur
		}
		for i := 1; i < len(ks); i++ {
			ks[i].x = adj(ks[i].x, ks[i-1].x)
			ks[i].y = adj(ks[i].y, ks[i-1].y)
			ks[i].z = adj(ks[i].z, ks[i-1].z)
		}
	}

	rot := map[int][]anmKey{}
	tr := map[int][]anmKey{}
	for i, r := range offs {
		id := u16(streamOff + 6 + (i+1)*14) // block i is named by the NEXT id
		var ks []anmKey
		for p := streamOff + r[0]*8; p+8 <= streamOff+r[1]*8; p += 8 {
			ks = append(ks, anmKey{u16(p + 6), ang(u16(p)), ang(u16(p + 2)), ang(u16(p + 4)), p})
		}
		if len(ks) > 0 {
			if os.Getenv("NOUNWRAP") == "" {
				unwrap(ks)
			}
			rot[id] = ks
		}
		t0, t1 := streamOff+r[2]*8, streamOff+r[3]*8
		if t1-t0 > 16 { // a real translation track, not a single constant
			var ts []anmKey
			for p := t0; p+16 <= t1; p += 16 {
				ts = append(ts, anmKey{int(f32(p + 12)), f32(p), f32(p + 4), f32(p + 8), p})
			}
			tr[id] = ts
		}
	}
	return fc, rot, tr
}

// boneMap returns MDL bone index -> ANM boneID for skeleton `skel`, read from
// docs/skeleton_bone_maps.csv (see docs/bone_id_map.md). Empty => identity mapping.
func boneMap(skel string, nb int) []int {
	m := make([]int, nb)
	for i := range m {
		m[i] = i
	}
	if skel == "" {
		return m
	}
	b, err := os.ReadFile("docs/skeleton_bone_maps.csv")
	if err != nil {
		fmt.Fprintln(os.Stderr, "  SKEL set but docs/skeleton_bone_maps.csv unreadable:", err)
		return m
	}
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimSpace(ln), ",")
		if len(f) < 4 || f[0] != skel {
			continue
		}
		for i := range m {
			m[i] = -1
		}
		for _, pair := range strings.Fields(f[3]) {
			var idx, id int
			if _, e := fmt.Sscanf(pair, "%d:%x", &idx, &id); e == nil && idx < nb {
				m[idx] = id
			}
		}
		return m
	}
	fmt.Fprintf(os.Stderr, "  skeleton %s not found in docs/skeleton_bone_maps.csv\n", skel)
	return m
}

// sampleEuler linearly interpolates sparse euler keyframes at frame f.
// warning: straight lerp; fine for the small per-key deltas here.
func sampleEuler(ks []anmKey, f int) [3]float64 {
	if f <= ks[0].f {
		return [3]float64{ks[0].x, ks[0].y, ks[0].z}
	}
	last := ks[len(ks)-1]
	if f >= last.f {
		return [3]float64{last.x, last.y, last.z}
	}
	lo, hi := 0, len(ks)-1
	for lo+1 < hi {
		m := (lo + hi) / 2
		if ks[m].f <= f {
			lo = m
		} else {
			hi = m
		}
	}
	a, b := ks[lo], ks[hi]
	t := float64(f-a.f) / float64(b.f-a.f)
	return [3]float64{a.x + (b.x-a.x)*t, a.y + (b.y-a.y)*t, a.z + (b.z-a.z)*t}
}

// writeSkinnedHTML emits a Three.js page that interpolates the ANM keyframes and
// CPU-skins the mesh every RENDER frame (not a coarse pre-baked subsample), so a
// long dance plays smoothly at native rate. It ships: the bind skeleton (parent +
// bind rot/scl/pos), each bone's sparse euler keyframes, and per-vertex
// bone-local position + bone index; JS poses the skeleton and skins per frame.
func writeSkinnedHTML(path string, uvs [][2]float64, faces []face, pomdir string, texBase int, outBone []int, outLocal []vtx, parent []int, brot, bscl, bpos [][4]float64, fc int, anim map[int][]anmKey, atr [][]anmKey) {
	groups := map[string][]face{}
	var order []string
	for _, f := range faces {
		if _, ok := groups[f.mat]; !ok {
			order = append(order, f.mat)
		}
		groups[f.mat] = append(groups[f.mat], f)
	}
	sort.Strings(order)
	var sb strings.Builder
	sb.WriteString("const GROUPS=[\n")
	for _, mat := range order {
		var loc, uv, bi strings.Builder
		for _, f := range groups[mat] {
			for _, vi := range []int{f.a, f.b, f.c} {
				k := vi - 1
				l := outLocal[k]
				fmt.Fprintf(&loc, "%.4f,%.4f,%.4f,", l.x, l.y, l.z)
				fmt.Fprintf(&uv, "%.5f,%.5f,", uvs[k][0], vOut(uvs[k][1]))
				b := outBone[k]
				if b < 0 {
					b = 0
				}
				fmt.Fprintf(&bi, "%d,", b)
			}
		}
		var ti, pi int
		fmt.Sscanf(mat, "mat_%d_%d", &ti, &pi)
		copyTex(objOutDir, pomdir, texBase, ti, pi)
		texFile := fmt.Sprintf("tex_%d_%d.png", ti, pi)
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), texFile)); err != nil {
			texFile = "" // JS falls back to normal-material so mesh is still visible
		}
		fmt.Fprintf(&sb, "{tex:%q,loc:[%s],uv:[%s],bi:[%s]},\n", texFile, loc.String(), uv.String(), bi.String())
	}
	sb.WriteString("];\n")

	// bind skeleton + per-bone keyframes
	fmt.Fprintf(&sb, "const FC=%d;\nconst BONES=[\n", fc)
	for i := range parent {
		var k string
		if ks, ok := anim[i]; ok {
			var kb strings.Builder
			for _, key := range ks {
				fmt.Fprintf(&kb, "%d,%.4f,%.4f,%.4f,", key.f, key.x, key.y, key.z)
			}
			k = "[" + kb.String() + "]"
		} else {
			k = "null"
		}
		tk := "null" // animated translation (the root bone carries stage motion)
		if i < len(atr) && atr[i] != nil {
			var tb strings.Builder
			for _, key := range atr[i] {
				fmt.Fprintf(&tb, "%d,%.3f,%.3f,%.3f,", key.f, key.x, key.y, key.z)
			}
			tk = "[" + tb.String() + "]"
		}
		fmt.Fprintf(&sb, "{p:%d,r:[%.4f,%.4f,%.4f],s:[%.4f,%.4f,%.4f],t:[%.3f,%.3f,%.3f],k:%s,tk:%s},\n",
			parent[i], brot[i][0], brot[i][1], brot[i][2], bscl[i][0], bscl[i][1], bscl[i][2],
			bpos[i][0], bpos[i][1], bpos[i][2], k, tk)
	}
	sb.WriteString("];\n")

	importmap := cdnImportMap
	three, e1 := os.ReadFile("third_party/three/three.module.js")
	orbit, e2 := os.ReadFile("third_party/three/OrbitControls.js")
	if e1 == nil && e2 == nil {
		tURI := "data:text/javascript;base64," + base64.StdEncoding.EncodeToString(three)
		oURI := "data:text/javascript;base64," + base64.StdEncoding.EncodeToString(orbit)
		importmap = fmt.Sprintf(`<script type="importmap">{"imports":{"three":%q,"three/addons/controls/OrbitControls.js":%q}}</script>`, tURI, oURI)
	}
	html := strings.Replace(skinnedTemplate, "/*DATA*/", sb.String(), 1)
	html = strings.Replace(html, "/*IMPORTMAP*/", importmap, 1)
	os.WriteFile(path, []byte(html), 0o644)
}

const skinnedTemplate = `<!doctype html><html><head><meta charset="utf-8"><title>iM@S skinned anim</title>
<style>body{margin:0;overflow:hidden;background:#202830;font-family:sans-serif}
#i{position:fixed;top:8px;left:8px;color:#cde;font-size:13px}
#c{position:fixed;bottom:10px;left:10px;right:10px;display:flex;gap:8px;align-items:center;color:#cde}#s{flex:1}
#sp{width:60px}</style>
/*IMPORTMAP*/
</head><body><div id="i">drag=orbit · scroll=zoom · interpolated skinned anim</div>
<div id="c"><button id="p">⏸</button><input type="range" id="s" min="0" value="0" step="0.5"><span id="l">0</span>
<label>speed<input type="range" id="sp" min="0.25" max="4" step="0.25" value="1"></label>
<label><input type="checkbox" id="sk"> skeleton</label><label><input type="checkbox" id="mh" checked> mesh</label></div>
<script type="module">
import * as THREE from 'three';
import {OrbitControls} from 'three/addons/controls/OrbitControls.js';
/*DATA*/
// ---- skeleton posing (math mirrors convert_mdl: row-vector, R = Rx*Ry*Rz) ----
function mul3(a,b){const c=new Array(9);for(let i=0;i<3;i++)for(let j=0;j<3;j++)c[i*3+j]=a[i*3]*b[j]+a[i*3+1]*b[3+j]+a[i*3+2]*b[6+j];return c;}
function boneMat(rx,ry,rz,sx,sy,sz,tx,ty,tz){
 const cx=Math.cos(rx),nx=Math.sin(rx),cy=Math.cos(ry),ny=Math.sin(ry),cz=Math.cos(rz),nz=Math.sin(rz);
 const Rx=[1,0,0,0,cx,nx,0,-nx,cx],Ry=[cy,0,-ny,0,1,0,ny,0,cy],Rz=[cz,nz,0,-nz,cz,0,0,0,1];
 const R=mul3(mul3(Rx,Ry),Rz);
 return [R[0]*sx,R[1]*sx,R[2]*sx,0, R[3]*sy,R[4]*sy,R[5]*sy,0, R[6]*sz,R[7]*sz,R[8]*sz,0, tx,ty,tz,1];
}
function mul4(a,b){const c=new Array(16);for(let i=0;i<4;i++)for(let j=0;j<4;j++){let s=0;for(let k=0;k<4;k++)s+=a[i*4+k]*b[k*4+j];c[i*4+j]=s;}return c;}
function euler(k,f){ // interpolate flat keyframes [f,x,y,z,...] at frame f
 const n=k.length/4;
 if(f<=k[0])return [k[1],k[2],k[3]];
 if(f>=k[(n-1)*4])return [k[(n-1)*4+1],k[(n-1)*4+2],k[(n-1)*4+3]];
 let lo=0,hi=n-1; while(lo+1<hi){const m=(lo+hi)>>1; if(k[m*4]<=f)lo=m; else hi=m;}
 const fa=k[lo*4],t=(f-fa)/(k[hi*4]-fa),b=lo*4,c=hi*4;
 return [k[b+1]+(k[c+1]-k[b+1])*t,k[b+2]+(k[c+2]-k[b+2])*t,k[b+3]+(k[c+3]-k[b+3])*t];
}
const world=new Array(BONES.length);
function pose(f){
 for(let i=0;i<BONES.length;i++){const b=BONES[i];
  const r=b.k?euler(b.k,f):b.r;          // ANM euler is ABSOLUTE: replaces bind rotation
  const t=b.tk?euler(b.tk,f):b.t;        // root bone carries stage motion
  const L=boneMat(r[0],r[1],r[2],b.s[0],b.s[1],b.s[2],t[0],t[1],t[2]);
  world[i]=(b.p>=0&&b.p<i)?mul4(L,world[b.p]):L;}
 return world;
}
// ---- scene ----
const scene=new THREE.Scene();scene.background=new THREE.Color(0x202830);
const cam=new THREE.PerspectiveCamera(45,innerWidth/innerHeight,0.1,1e6);
const rn=new THREE.WebGLRenderer({antialias:true});rn.setSize(innerWidth,innerHeight);document.body.appendChild(rn.domElement);
const ctl=new OrbitControls(cam,rn.domElement);
const root=new THREE.Group();scene.add(root);
const box=new THREE.Box3();const ld=new THREE.TextureLoader();
const G=[];
for(const g of GROUPS){
 const geo=new THREE.BufferGeometry();
 const pa=new THREE.Float32BufferAttribute(new Float32Array(g.loc.length),3);
 geo.setAttribute('position',pa);
 geo.setAttribute('uv',new THREE.Float32BufferAttribute(g.uv,2));
 let mat;
 if(g.tex){const t=ld.load(g.tex);t.colorSpace=THREE.SRGBColorSpace;t.flipY=false;
   mat=new THREE.MeshBasicMaterial({map:t,transparent:true,alphaTest:0.4,side:THREE.DoubleSide});}
 else mat=new THREE.MeshNormalMaterial({side:THREE.DoubleSide});
 root.add(new THREE.Mesh(geo,mat));
 G.push({attr:pa,loc:g.loc,bi:g.bi});
}
// ---- skeleton overlay: same pose(), drawn as joints + parent->child bones ----
const skel=new THREE.Group();root.add(skel);
const jgeo=new THREE.BufferGeometry();
const jpos=new Float32Array(BONES.length*3);
jgeo.setAttribute('position',new THREE.BufferAttribute(jpos,3));
skel.add(new THREE.Points(jgeo,new THREE.PointsMaterial({color:0xffcc33,size:2.5,sizeAttenuation:false,depthTest:false})));
const linked=[];for(let i=0;i<BONES.length;i++)if(BONES[i].p>=0&&BONES[i].p<i)linked.push(i);
const lgeo=new THREE.BufferGeometry();
const lpos=new Float32Array(linked.length*6);
lgeo.setAttribute('position',new THREE.BufferAttribute(lpos,3));
skel.add(new THREE.LineSegments(lgeo,new THREE.LineBasicMaterial({color:0x66ccff,depthTest:false})));
skel.visible=false;

function setFrame(f){
 const W=pose(f);
 for(const g of G){const a=g.attr.array,loc=g.loc,bi=g.bi,n=bi.length;
  for(let v=0;v<n;v++){const o=v*3,M=W[bi[v]],x=loc[o],y=loc[o+1],z=loc[o+2];
   a[o]=x*M[0]+y*M[4]+z*M[8]+M[12]; a[o+1]=x*M[1]+y*M[5]+z*M[9]+M[13]; a[o+2]=x*M[2]+y*M[6]+z*M[10]+M[14];}
  g.attr.needsUpdate=true;}
 if(skel.visible){
  for(let i=0;i<BONES.length;i++){const M=W[i];jpos[i*3]=M[12];jpos[i*3+1]=M[13];jpos[i*3+2]=M[14];}
  let n=0;for(const i of linked){const P=W[BONES[i].p],M=W[i];
   lpos[n++]=P[12];lpos[n++]=P[13];lpos[n++]=P[14];
   lpos[n++]=M[12];lpos[n++]=M[13];lpos[n++]=M[14];}
  jgeo.attributes.position.needsUpdate=true;lgeo.attributes.position.needsUpdate=true;}
}
setFrame(0);
window.setFrame=setFrame;window.pose=pose;window.G=G;window.FC=FC;window.BONES=BONES; // debug hooks
for(const m of root.children){if(!m.geometry)continue;m.geometry.computeBoundingBox();box.union(m.geometry.boundingBox);}
const ctr=box.getCenter(new THREE.Vector3());const sz=box.getSize(new THREE.Vector3());
const r=Math.max(sz.x,sz.y,sz.z)||100;root.position.set(-ctr.x,-ctr.y,-ctr.z);
cam.position.set(0,0,r*1.7);ctl.target.set(0,0,0);ctl.update();
scene.add(new THREE.HemisphereLight(0xffffff,0x445566,1.4));
addEventListener('resize',()=>{cam.aspect=innerWidth/innerHeight;cam.updateProjectionMatrix();rn.setSize(innerWidth,innerHeight);});
// ---- playback: advance at native ~60fps * speed, interpolate every render frame ----
let playing=true,t=0,last=performance.now(),speed=1;
const sl=document.getElementById('s'),lb=document.getElementById('l'),pb=document.getElementById('p'),sp=document.getElementById('sp');
sl.max=FC;
pb.onclick=()=>{playing=!playing;pb.textContent=playing?'⏸':'▶';};
sl.oninput=()=>{playing=false;pb.textContent='▶';t=+sl.value;};
sp.oninput=()=>{speed=+sp.value;};
const skc=document.getElementById('sk'),mhc=document.getElementById('mh');
skc.onchange=()=>{skel.visible=skc.checked;setFrame(t);};
mhc.onchange=()=>{for(const m of root.children)if(m.geometry)m.visible=mhc.checked;};
(function loop(now){requestAnimationFrame(loop);ctl.update();
 const dt=(now-last)/1000;last=now;
 if(playing){t=(t+dt*60*speed)%FC;sl.value=t;}
 lb.textContent=t.toFixed(0);
 setFrame(t);
 rn.render(scene,cam);})(performance.now());
</script></body></html>`

const cdnImportMap = `<script type="importmap">{"imports":{"three":"https://unpkg.com/three@0.160.0/build/three.module.js","three/addons/":"https://unpkg.com/three@0.160.0/examples/jsm/"}}</script>`

const htmlTemplate = `<!doctype html><html><head><meta charset="utf-8"><title>iM@S model</title>
<style>body{margin:0;overflow:hidden;background:#202830;font-family:sans-serif}
#i{position:fixed;top:8px;left:8px;color:#cde;font-size:13px}</style>
/*IMPORTMAP*/
<style>#c{position:fixed;bottom:10px;left:10px;right:10px;display:none;gap:8px;align-items:center;color:#cde}#s{flex:1}</style>
</head><body><div id="i">drag=orbit · scroll=zoom · right-drag=pan</div>
<div id="c"><button id="p">⏸</button><input type="range" id="s" min="0" value="0"><span id="l">0</span></div>
<script type="module">
import * as THREE from 'three';
import {OrbitControls} from 'three/addons/controls/OrbitControls.js';
/*DATA*/
const scene=new THREE.Scene();scene.background=new THREE.Color(0x202830);
const cam=new THREE.PerspectiveCamera(45,innerWidth/innerHeight,0.1,100000);
const rn=new THREE.WebGLRenderer({antialias:true});rn.setSize(innerWidth,innerHeight);document.body.appendChild(rn.domElement);
const ctl=new OrbitControls(cam,rn.domElement);
const root=new THREE.Group();scene.add(root);
const box=new THREE.Box3();const ld=new THREE.TextureLoader();
const attrs=[]; // per-group position attribute, for morph updates
for(const g of GROUPS){
 const geo=new THREE.BufferGeometry();
 const pa=new THREE.Float32BufferAttribute(g.pos,3);
 geo.setAttribute('position',pa);attrs.push(pa);
 geo.setAttribute('uv',new THREE.Float32BufferAttribute(g.uv,2));
 geo.computeVertexNormals();
 let mat;
 if(g.tex){const t=ld.load(g.tex);t.colorSpace=THREE.SRGBColorSpace;t.flipY=false;
   mat=new THREE.MeshBasicMaterial({map:t,transparent:true,alphaTest:0.4,side:THREE.DoubleSide});}
 else mat=new THREE.MeshNormalMaterial({side:THREE.DoubleSide});
 const m=new THREE.Mesh(geo,mat);root.add(m);geo.computeBoundingBox();box.union(geo.boundingBox);
}
const c=box.getCenter(new THREE.Vector3());const s=box.getSize(new THREE.Vector3());
const r=Math.max(s.x,s.y,s.z);root.position.set(-c.x,-c.y,-c.z);
cam.position.set(0,0,r*1.6);ctl.target.set(0,0,0);ctl.update();
scene.add(new THREE.HemisphereLight(0xffffff,0x445566,1.4));
addEventListener('resize',()=>{cam.aspect=innerWidth/innerHeight;cam.updateProjectionMatrix();rn.setSize(innerWidth,innerHeight);});
// ---- BVA morph animation ----
let playing=true,t=0,last=0;
function setFrame(f){
 for(const mv of MOVING){const o=f*3;const x=mv.fr[o],y=mv.fr[o+1],z=mv.fr[o+2];
  for(const [g,i] of mv.loc){const a=attrs[g];a.array[i]=x;a.array[i+1]=y;a.array[i+2]=z;a.needsUpdate=true;}}
}
if(typeof MOVING!=='undefined'&&MOVING.length&&NFRAMES>0){
 document.getElementById('c').style.display='flex';
 const sl=document.getElementById('s'),lb=document.getElementById('l'),pb=document.getElementById('p');
 sl.max=NFRAMES-1;
 pb.onclick=()=>{playing=!playing;pb.textContent=playing?'⏸':'▶';};
 sl.oninput=()=>{playing=false;pb.textContent='▶';t=+sl.value;setFrame(t);lb.textContent=t;};
 setFrame(0);
 (function loop(now){requestAnimationFrame(loop);ctl.update();
  if(playing&&now-last>66){t=(t+1)%NFRAMES;setFrame(t);sl.value=t;lb.textContent=t;last=now;}
  rn.render(scene,cam);})(0);
}else{
 (function loop(){requestAnimationFrame(loop);ctl.update();rn.render(scene,cam);})();
}
</script></body></html>`

func avg(list []rvtx, idxs ...int) rvtx {
	var s vtx
	n := 0.0
	bone, local := -1, vtx{}
	for _, i := range idxs {
		if i >= 0 && i < len(list) {
			s.x += list[i].pos.x
			s.y += list[i].pos.y
			s.z += list[i].pos.z
			n++
			if bone < 0 && list[i].bone >= 0 { // for skinning: bind to 1st real source
				bone, local = list[i].bone, list[i].local
			}
		}
	}
	if n > 0 {
		s.x /= n
		s.y /= n
		s.z /= n
	}
	// pos = world-space average (static path); bone/local approximate the vert to
	// its first real source bone so the skinned path has no bone=-1 (would NaN).
	return rvtx{s, -1, bone, local}
}

// tri-strip (list of 1-based vertex indices) -> triangles, alternating winding.
func stripToTris(s []int, matName string) []face {
	var out []face
	for k := 0; k+2 < len(s); k++ {
		a, b, c := s[k], s[k+1], s[k+2]
		if a == b || b == c || a == c {
			continue // degenerate
		}
		if k%2 == 0 {
			out = append(out, face{a, b, c, matName})
		} else {
			out = append(out, face{a, c, b, matName})
		}
	}
	return out
}

func writeOBJ(path string, verts []vtx, uvs [][2]float64, faces []face) {
	f, _ := os.Create(path)
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	for _, v := range verts {
		fmt.Fprintf(w, "v %.5f %.5f %.5f\n", v.x, v.y, v.z)
	}
	for _, u := range uvs {
		fmt.Fprintf(w, "vt %.6f %.6f\n", u[0], 1-u[1])
	}
	cur := ""
	for _, fc := range faces {
		if fc.mat != cur {
			fmt.Fprintf(w, "usemtl %s\n", fc.mat)
			cur = fc.mat
		}
		fmt.Fprintf(w, "f %d/%d %d/%d %d/%d\n", fc.a, fc.a, fc.b, fc.b, fc.c, fc.c)
	}
}

// ---- gallery export -------------------------------------------------------------------

type vgroup struct {
	Tex  int       `json:"ti"` // material texIdx — resolved against a texture list at runtime
	Pal  int       `json:"pi"` // palIdx
	Loc  []float64 `json:"loc"`
	UV   []float64 `json:"uv"`
	Bone []int     `json:"bi"`
}
type vbone struct {
	P int        `json:"p"`
	R [3]float64 `json:"r"`
	S [3]float64 `json:"s"`
	T [3]float64 `json:"t"`
}

// vbva is one BVA morph set, ready for the viewer. Percentages stay as raw bytes in base64:
// a 154-vert x 56-frame set is 25 872 numbers, which costs ~90 kB as JSON text and ~34 kB
// as base64, and the whole nine-slot rig ships with every model.
type vbva struct {
	N int       `json:"n"` // vert count
	F int       `json:"f"` // frame count
	G []float64 `json:"g"` // base "global" xyz, flat
	L []float64 `json:"l"` // base "local" xyz, flat — pos = g + l*(pct/255)
	P string    `json:"p"` // base64 of F*N*3 UNSIGNED percentages
	M []int     `json:"m"` // flat [groupIdx, cornerIdx, bvaVert] triples into the mesh
}
type vmodel struct {
	Bones  []vbone  `json:"bones"`
	Groups []vgroup `json:"groups"`
	// The nine morph slots at ctrl3d +0x19AC (docs/bva_format.md). Slots 7/8 normally repeat
	// 5/6, so payloads are deduplicated by id and Slots indexes into BVA.
	Slots []int            `json:"bvaSlots,omitempty"`
	BVA   map[string]*vbva `json:"bva,omitempty"`
}

// writeViewerJSON emits mesh + bind skeleton for the gallery viewer, and copies every
// texture the supplied list needs into <dir>/tex/<pom>_<pal>.png.
func writeViewerJSON(path, pomdir string, uvs [][2]float64, faces []face, outBone []int,
	outLocal []vtx, parent []int, brot, bscl, bpos [][4]float64,
	outOff []int, bvaIDs []int, bvadir string) {
	byMat := map[string][]face{}
	var order []string
	for _, f := range faces {
		if _, ok := byMat[f.mat]; !ok {
			order = append(order, f.mat)
		}
		byMat[f.mat] = append(byMat[f.mat], f)
	}
	sort.Strings(order)

	m := vmodel{}
	for i := range parent {
		m.Bones = append(m.Bones, vbone{parent[i],
			[3]float64{brot[i][0], brot[i][1], brot[i][2]},
			[3]float64{bscl[i][0], bscl[i][1], bscl[i][2]},
			[3]float64{bpos[i][0], bpos[i][1], bpos[i][2]}})
	}
	// corners[i] = {groupIdx, cornerIdx, sourceVertexIdx} — the bridge from a BVA's MDL
	// file-offset table back to positions in the emitted per-group buffers.
	var corners [][3]int
	texDir := filepath.Join(filepath.Dir(path), "tex")
	os.MkdirAll(texDir, 0o755)
	for _, mat := range order {
		var ti, pi int
		fmt.Sscanf(mat, "mat_%d_%d", &ti, &pi)
		g := vgroup{Tex: ti, Pal: pi}
		gi, ci := len(m.Groups), 0
		for _, f := range byMat[mat] {
			for _, vi := range []int{f.a, f.b, f.c} {
				k := vi - 1
				l := outLocal[k]
				g.Loc = append(g.Loc, round(l.x), round(l.y), round(l.z))
				g.UV = append(g.UV, round(uvs[k][0]), round(uvs[k][1]))
				b := outBone[k]
				if b < 0 {
					b = 0
				}
				g.Bone = append(g.Bone, b)
				corners = append(corners, [3]int{gi, ci, k})
				ci++
			}
		}
		m.Groups = append(m.Groups, g)
		// copy the texture for this material under its POM id, so several models can share
		if n := pomID(0, ti); n > 0 {
			copyPom(texDir, pomdir, n, pi)
		}
	}
	// ---- BVA morph slots ----
	if len(bvaIDs) > 0 {
		m.BVA = map[string]*vbva{}
		for _, id := range bvaIDs {
			m.Slots = append(m.Slots, id)
			key := fmt.Sprint(id)
			if id <= 0 || m.BVA[key] != nil {
				continue // slots 7/8 repeat 5/6 — emit each payload once
			}
			p := filepath.Join(bvadir, fmt.Sprintf("%d.bva", id))
			if _, err := os.Stat(p); err != nil {
				fmt.Fprintf(os.Stderr, "bva %d: %v\n", id, err)
				continue
			}
			offMap, global, local, frames := loadBVA(p)
			v := &vbva{N: len(global), F: len(frames)}
			for i := range global {
				v.G = append(v.G, round(global[i].x), round(global[i].y), round(global[i].z))
				v.L = append(v.L, round(local[i].x), round(local[i].y), round(local[i].z))
			}
			var pct []byte
			for _, f := range frames {
				pct = append(pct, f...)
			}
			v.P = base64.StdEncoding.EncodeToString(pct)
			for _, c := range corners {
				if bi, ok := offMap[outOff[c[2]]]; ok {
					v.M = append(v.M, c[0], c[1], bi)
				}
			}
			if len(v.M) == 0 {
				fmt.Fprintf(os.Stderr, "bva %d: no vertex overlap with this model\n", id)
			}
			m.BVA[key] = v
		}
	}

	b, err := json.Marshal(m)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		log.Fatal(err)
	}
}

// round also scrubs non-finite values: mdl 9320 carries bones whose matrices work out to
// NaN, and encoding/json refuses to marshal those. 0 keeps the rest of the model viewable.
func round(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*1e4) / 1e4
}

// copyPom copies decoded POM <n> palette <pal> to <dir>/<n>_<pal>.png.
func copyPom(dir, pomdir string, n, pal int) {
	dst := filepath.Join(dir, fmt.Sprintf("%d_%d.png", n, pal))
	if _, err := os.Stat(dst); err == nil {
		return
	}
	for _, c := range []string{
		fmt.Sprintf("%04d_%d.png", n, pal),
		fmt.Sprintf("%04d.png", n),
		fmt.Sprintf("%04d_0.png", n),
	} {
		if b, err := os.ReadFile(filepath.Join(pomdir, c)); err == nil {
			os.WriteFile(dst, b, 0o644)
			return
		}
	}
}
