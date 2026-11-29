// convert_bmp — convert 24/32-bit Windows BMPs to PNG (stdlib only).
//
//	go run ./cmd/convert_bmp <indir> <outdir>
package main

import (
	"encoding/binary"
	"fmt"
	"github.com/Keropon/akemasu-tools/internal/cli"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

func conv(in, out string) error {
	b, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	if len(b) < 54 || b[0] != 'B' || b[1] != 'M' {
		return fmt.Errorf("not bmp")
	}
	dataOff := binary.LittleEndian.Uint32(b[0x0A:])
	w := int(int32(binary.LittleEndian.Uint32(b[0x12:])))
	h := int(int32(binary.LittleEndian.Uint32(b[0x16:])))
	bpp := int(binary.LittleEndian.Uint16(b[0x1C:]))
	flip := true
	if h < 0 {
		h = -h
		flip = false
	}
	if bpp != 24 && bpp != 32 {
		return fmt.Errorf("bpp %d unsupported", bpp)
	}
	bytesPP := bpp / 8
	rowSize := ((w*bytesPP + 3) / 4) * 4
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcY := y
		if flip {
			srcY = h - 1 - y
		}
		row := int(dataOff) + srcY*rowSize
		if row+w*bytesPP > len(b) {
			break
		}
		for x := 0; x < w; x++ {
			p := row + x*bytesPP
			bl, g, r := b[p], b[p+1], b[p+2]
			a := uint8(0xFF)
			if bytesPP == 4 {
				a = b[p+3]
				if a == 0 { // many PS2 assets store 0 alpha meaning opaque
					a = 0xFF
				}
			}
			img.SetRGBA(x, y, color.RGBA{r, g, bl, a})
		}
	}
	o, err := os.Create(out)
	if err != nil {
		return err
	}
	defer o.Close()
	return png.Encode(o, img)
}

func main() {
	cli.Usage(2, "usage: convert_bmp <indir> <outdir>")
	indir, outdir := os.Args[1], os.Args[2]
	os.MkdirAll(outdir, 0755)
	entries, _ := os.ReadDir(indir)
	n := 0
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".bmp") {
			continue
		}
		out := filepath.Join(outdir, strings.TrimSuffix(e.Name(), ".bmp")+".png")
		if err := conv(filepath.Join(indir, e.Name()), out); err != nil {
			fmt.Printf("  %s: %v\n", e.Name(), err)
			continue
		}
		n++
	}
	fmt.Printf("converted %d BMP -> PNG in %s\n", n, outdir)
}
