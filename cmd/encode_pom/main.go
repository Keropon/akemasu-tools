// encode_pom — encode an edited indexed PNG back into a POM. Reuses the original
// header + CLUTs and replaces ONLY the index array, so the output is byte-length-
// identical to the original (drop-in for in-place injection). Inverse of
// `convert_pom -indexed`.
//
// Each output pixel's colour is matched to the original's effective palette
// (CLUT after PS2SHIFT + alpha-scale, palette 0). In-palette edits map exactly
// (distance 0); off-palette colours snap to the nearest entry and are counted so
// you know if the edit strayed. Multi-palette POMs: only palette 0 is editable
// (all CLUTs share one index array); the others follow automatically.
//
//	go run ./cmd/encode_pom <orig.pom> <edited.png> <out.pom>
package main

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	_ "image/png"
	"os"
)

func ps2Unshift(pal [][4]byte) [][4]byte {
	if len(pal) != 256 {
		return pal
	}
	out := make([][4]byte, 256)
	for i := 0; i < 256; i++ {
		out[i] = pal[(i&0xE7)|((i&0x08)<<1)|((i&0x10)>>1)]
	}
	return out
}

func main() {
	if len(os.Args) < 4 {
		fmt.Println("usage: encode_pom <orig.pom> <edited.png> <out.pom>")
		os.Exit(1)
	}
	d, err := os.ReadFile(os.Args[1])
	if err != nil || len(d) < 0x40 || string(d[0:3]) != "POM" {
		fmt.Println("bad orig POM")
		os.Exit(1)
	}
	h := int(binary.LittleEndian.Uint32(d[4:]))
	w := int(binary.LittleEndian.Uint32(d[8:]))
	palCount := int(binary.LittleEndian.Uint16(d[0x1A:]))
	flags := d[0x22]
	psp := d[0x28]
	bpp := 8
	if flags&0x40 != 0 {
		bpp = 4
	}
	n := 1 << bpp
	// effective palette 0 = scale(shift(clut0)) as NRGBA — the colours baked into
	// the .idx.png.
	clut := make([][4]byte, n)
	for k := 0; k < n; k++ {
		o := 0x40 + k*4
		clut[k] = [4]byte{d[o], d[o+1], d[o+2], d[o+3]}
	}
	src := clut
	if bpp == 8 && psp == 0 {
		src = ps2Unshift(clut)
	}
	eff := make([]color.NRGBA, n)
	exact := map[color.NRGBA]int{}
	for i := 0; i < n; i++ {
		c := src[i]
		a := int(c[3]) * 255 / 128
		if a > 255 {
			a = 255
		}
		e := color.NRGBA{R: c[0], G: c[1], B: c[2], A: byte(a)}
		eff[i] = e
		if _, ok := exact[e]; !ok {
			exact[e] = i // first index wins for duplicate colours
		}
	}

	pf, err := os.Open(os.Args[2])
	if err != nil {
		fmt.Println("open png:", err)
		os.Exit(1)
	}
	img, _, err := image.Decode(pf)
	pf.Close()
	if err != nil {
		fmt.Println("decode png:", err)
		os.Exit(1)
	}
	b := img.Bounds()
	if b.Dx() != w || b.Dy() != h {
		fmt.Printf("dim mismatch: png %dx%d vs pom %dx%d\n", b.Dx(), b.Dy(), w, h)
		os.Exit(1)
	}

	// An indexed PNG that still carries the POM's palette keeps its indices as they
	// are: matching by colour would merge duplicate palette entries, which the other
	// palettes of a multi-palette POM may tell apart.
	pal, keep := img.(*image.Paletted)
	keep = keep && len(pal.Palette) <= n
	for i := 0; keep && i < len(pal.Palette); i++ {
		keep = color.NRGBAModel.Convert(pal.Palette[i]).(color.NRGBA) == eff[i]
	}

	idx := make([]byte, w*h)
	off := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if keep {
				idx[y*w+x] = pal.ColorIndexAt(b.Min.X+x, b.Min.Y+y)
				continue
			}
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			if j, ok := exact[c]; ok {
				idx[y*w+x] = byte(j)
				continue
			}
			// nearest (RGBA) — off-palette edit
			best, bd := 0, 1<<30
			for j := 0; j < n; j++ {
				e := eff[j]
				dr := int(c.R) - int(e.R)
				dg := int(c.G) - int(e.G)
				db := int(c.B) - int(e.B)
				da := int(c.A) - int(e.A)
				dd := dr*dr + dg*dg + db*db + da*da
				if dd < bd {
					bd = dd
					best = j
				}
			}
			idx[y*w+x] = byte(best)
			off++
		}
	}

	// pack indices into the tex region, cloning everything else verbatim.
	palBytes := n * 4 * (palCount + 1)
	texStart := 0x40 + palBytes
	texLen := w * h * bpp / 8
	if texStart+texLen > len(d) {
		fmt.Println("tex region past EOF")
		os.Exit(1)
	}
	out := make([]byte, len(d))
	copy(out, d)
	if bpp == 8 {
		copy(out[texStart:texStart+texLen], idx)
	} else {
		for k := 0; k < texLen; k++ {
			out[texStart+k] = idx[2*k] | idx[2*k+1]<<4
		}
	}
	if err := os.WriteFile(os.Args[3], out, 0o644); err != nil {
		fmt.Println("write:", err)
		os.Exit(1)
	}
	fmt.Printf("%s -> %s  (%dx%d bpp%d, len=%d, off-palette px=%d)\n",
		os.Args[2], os.Args[3], w, h, bpp, len(out), off)
}
