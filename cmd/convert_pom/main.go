// convert_pom — decode iM@S arcade POM textures to PNG (Go stdlib, no deps).
// Ported from the reference Noesis plugin readPom. POM = palettized image (4/8 bpp),
// optionally PSP-swizzled, with one or more CLUTs. Emits one PNG per palette.
//
// Alpha is straight (non-premultiplied), matching the Noesis plugin and the game.
// Emitted as image.NRGBA — NOT image.RGBA, which Go treats as alpha-premultiplied
// and would corrupt every non-opaque pixel on png.Encode.
//
// -indexed emits an editor-friendly INDEXED PNG instead (CLUT baked in as the PNG
// palette, PS2SHIFT-folded, per-entry alpha via tRNS) plus a .gpl palette sidecar
// per CLUT. An indexed-color editor (Aseprite) then enforces the fixed palette on
// every stroke, and the paletted indices ARE the POM indices — encode_pom copies them
// straight back (exact, no re-quantization). Multi-palette POMs emit one indexed
// PNG (palette 0) + N .gpl files to swap-preview each recolor variant.
//
//	go run ./cmd/convert_pom [-indexed] <file.pom | dir> [outdir]
package main

import (
	"github.com/Keropon/akemasu-tools/internal/cli"
	imasout "github.com/Keropon/akemasu-tools/pkg/out"

	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PSP GE texture swizzle: 16-byte x 8-row blocks, row-major over blocks.
func unswizzlePSP(buf []byte, byteWidth, height int) []byte {
	out := make([]byte, len(buf))
	rowblocks := byteWidth / 16
	for y := 0; y < height; y++ {
		for x := 0; x < byteWidth; x++ {
			blockAddr := ((x/16)+(y/8)*rowblocks)*16*8 + (y%8)*16 + x%16
			if blockAddr < len(buf) {
				out[y*byteWidth+x] = buf[blockAddr]
			}
		}
	}
	return out
}

// DECODEFLAG_PS2SHIFT: 256-entry CLUT stored with the two middle groups of 8
// swapped within each block of 32; reorder to linear.
func ps2Unshift(pal [][4]byte) [][4]byte {
	if len(pal) != 256 {
		return pal
	}
	out := make([][4]byte, 256)
	for i := 0; i < 256; i++ {
		j := (i & 0xE7) | ((i & 0x08) << 1) | ((i & 0x10) >> 1)
		out[i] = pal[j]
	}
	return out
}

func decodePOM(data []byte) ([]*image.NRGBA, int, int, int, error) {
	if len(data) < 0x40 || string(data[0:3]) != "POM" {
		return nil, 0, 0, 0, fmt.Errorf("not a POM")
	}
	height := int(binary.LittleEndian.Uint32(data[4:]))
	width := int(binary.LittleEndian.Uint32(data[8:]))
	isSwizzled := binary.LittleEndian.Uint16(data[0x0C:]) & 0x08
	palCount := int(binary.LittleEndian.Uint16(data[0x1A:]))
	flags := data[0x22]
	pspFlag := data[0x28]
	bpp := 8
	if flags&0x40 != 0 {
		bpp = 4
	}
	palSize := (1 << bpp) * 4
	pos := 0x40
	pals := make([][][4]byte, 0, palCount+1)
	for i := 0; i <= palCount; i++ {
		if pos+palSize > len(data) {
			return nil, 0, 0, 0, fmt.Errorf("palette past EOF")
		}
		p := make([][4]byte, 1<<bpp)
		for k := range p {
			o := pos + k*4
			p[k] = [4]byte{data[o], data[o+1], data[o+2], data[o+3]}
		}
		pals = append(pals, p)
		pos += palSize
	}
	texLen := width * height * bpp / 8
	if pos+texLen > len(data) {
		return nil, 0, 0, 0, fmt.Errorf("texdata past EOF (%d+%d>%d)", pos, texLen, len(data))
	}
	tex := data[pos : pos+texLen]
	if isSwizzled != 0 {
		tex = unswizzlePSP(tex, width*bpp/8, height)
	}
	// expand to per-pixel palette indices
	idx := make([]byte, width*height)
	if bpp == 8 {
		copy(idx, tex)
	} else {
		for k, b := range tex {
			idx[2*k] = b & 0x0F
			idx[2*k+1] = b >> 4
		}
	}
	// NRGBA (straight alpha) — NOT image.RGBA: RGBA is alpha-PREMULTIPLIED in Go's
	// model, so png.Encode would un-premultiply our straight values and corrupt
	// every non-opaque pixel. NRGBA serializes straight alpha faithfully.
	var imgs []*image.NRGBA
	for _, pal := range pals {
		p := pal
		if bpp == 8 && pspFlag == 0 {
			p = ps2Unshift(pal)
		}
		img := image.NewNRGBA(image.Rect(0, 0, width, height))
		for k := 0; k < width*height; k++ {
			c := p[idx[k]]
			a := int(c[3]) * 255 / 128
			if a > 255 {
				a = 255
			}
			img.Pix[k*4] = c[0]
			img.Pix[k*4+1] = c[1]
			img.Pix[k*4+2] = c[2]
			img.Pix[k*4+3] = byte(a)
		}
		imgs = append(imgs, img)
	}
	_ = color.RGBA{}
	return imgs, width, height, bpp, nil
}

func writePNG(path string, im image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, im); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// exportIndexed writes an editable indexed PNG (palette 0 baked in: effective
// post-shift CLUT colors + per-entry alpha via tRNS) plus a .gpl palette sidecar
// per CLUT. The paletted indices ARE the POM indices — encode_pom copies them back
// verbatim, so the round-trip is exact and the fixed palette is enforced by the
// editor. Corpus POMs are never swizzled, so no unswizzle path here.
func exportIndexed(data []byte, name, outdir string) error {
	if len(data) < 0x40 || string(data[0:3]) != "POM" {
		return fmt.Errorf("not a POM")
	}
	height := int(binary.LittleEndian.Uint32(data[4:]))
	width := int(binary.LittleEndian.Uint32(data[8:]))
	palCount := int(binary.LittleEndian.Uint16(data[0x1A:]))
	flags := data[0x22]
	pspFlag := data[0x28]
	bpp := 8
	if flags&0x40 != 0 {
		bpp = 4
	}
	n := 1 << bpp
	palSize := n * 4
	pos := 0x40
	pals := make([][][4]byte, 0, palCount+1)
	for i := 0; i <= palCount; i++ {
		if pos+palSize > len(data) {
			return fmt.Errorf("palette past EOF")
		}
		p := make([][4]byte, n)
		for k := range p {
			o := pos + k*4
			p[k] = [4]byte{data[o], data[o+1], data[o+2], data[o+3]}
		}
		pals = append(pals, p)
		pos += palSize
	}
	texLen := width * height * bpp / 8
	if pos+texLen > len(data) {
		return fmt.Errorf("texdata past EOF")
	}
	tex := data[pos : pos+texLen]
	idx := make([]byte, width*height)
	if bpp == 8 {
		copy(idx, tex)
	} else {
		for k, b := range tex {
			idx[2*k] = b & 0x0F
			idx[2*k+1] = b >> 4
		}
	}
	// effective palette for one CLUT: eff[i] = scale(clut[shift(i)]); PS2SHIFT
	// applies only to 8bpp psp_flag==0 (matches decodePOM).
	effective := func(clut [][4]byte) color.Palette {
		src := clut
		if bpp == 8 && pspFlag == 0 {
			src = ps2Unshift(clut)
		}
		pal := make(color.Palette, n)
		for i := 0; i < n; i++ {
			c := src[i]
			a := int(c[3]) * 255 / 128
			if a > 255 {
				a = 255
			}
			pal[i] = color.NRGBA{R: c[0], G: c[1], B: c[2], A: byte(a)}
		}
		return pal
	}
	pimg := image.NewPaletted(image.Rect(0, 0, width, height), effective(pals[0]))
	copy(pimg.Pix, idx)
	if err := writePNG(filepath.Join(outdir, name+".idx.png"), pimg); err != nil {
		return err
	}
	// .gpl sidecars only for multi-palette POMs (to swap-preview recolor variants).
	// Single-palette POMs need none — the palette is already embedded in the PNG.
	if len(pals) > 1 {
		for p, clut := range pals {
			suffix := fmt.Sprintf("_p%d", p)
			if err := writeGPL(filepath.Join(outdir, name+suffix+".gpl"), name+suffix, effective(clut)); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeGPL writes a GIMP/Aseprite/Krita .gpl palette (RGB; alpha lives in the
// indexed PNG's tRNS). Entry order matches the PNG index order for swap alignment.
func writeGPL(path, name string, pal color.Palette) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	fmt.Fprintf(f, "GIMP Palette\nName: %s\nColumns: 16\n#\n", name)
	for i, c := range pal {
		r, g, b, _ := c.RGBA()
		fmt.Fprintf(f, "%3d %3d %3d\tidx%d\n", r>>8, g>>8, b>>8, i)
	}
	return f.Close()
}

func process(path, outdir string, indexed bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if indexed {
		return exportIndexed(data, name, outdir)
	}
	imgs, _, _, _, err := decodePOM(data)
	if err != nil {
		return err
	}
	for i, im := range imgs {
		suffix := ""
		if len(imgs) > 1 {
			suffix = fmt.Sprintf("_%d", i)
		}
		if err := writePNG(filepath.Join(outdir, name+suffix+".png"), im); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	cli.Usage(1, "usage: convert_pom [-indexed] <file.pom | dir> [outdir]\n  -indexed  write indexed PNG (for editing and encode_pom) instead of RGBA")
	indexed := false
	var pos []string
	for _, a := range os.Args[1:] {
		if a == "-indexed" {
			indexed = true
		} else {
			pos = append(pos, a)
		}
	}
	if len(pos) < 1 {
		fmt.Println("usage: convert_pom [-indexed] <file.pom|dir> [outdir]")
		os.Exit(1)
	}
	src := pos[0]
	sub := "png"
	if indexed {
		sub = "idxpng"
	}
	outdir := imasout.Conv("gfx", "pom", sub) // derived PNGs -> converted/gfx/pom/<format>/
	if len(pos) > 1 {
		outdir = pos[1]
	}
	os.MkdirAll(outdir, 0o755)
	verb := "decoded"
	if indexed {
		verb = "indexed"
	}
	fi, _ := os.Stat(src)
	if fi != nil && fi.IsDir() {
		files, _ := filepath.Glob(filepath.Join(src, "*.pom"))
		sort.Strings(files)
		ok, fail := 0, 0
		for _, f := range files {
			if err := process(f, outdir, indexed); err != nil {
				fail++
				if fail <= 20 {
					fmt.Printf("  FAIL %s: %v\n", filepath.Base(f), err)
				}
			} else {
				ok++
			}
		}
		fmt.Printf("%s %d/%d POMs -> %s (%d failed)\n", verb, ok, len(files), outdir, fail)
	} else {
		if err := process(src, outdir, indexed); err != nil {
			fmt.Println("error:", err)
			os.Exit(1)
		}
		fmt.Printf("%s -> %s\n", filepath.Base(src), outdir)
	}
}
