// convert_ipum — convert the game's .ipum movies into playable video.
//
// An .ipum file is a PS2 IPU (Image Processing Unit) movie wrapped in a
// DVD-friendly, 2048-byte-sector-aligned container of the game's own making.
// Strip that container off and what's left is exactly the plain "ipum" stream
// that ffmpeg's `ipu` demuxer/decoder already understands (see docs/ipum_format.md),
// so this tool only rewrites the container; it never touches the bitstream.
//
// Container (little-endian):
//
//	0x00 4  magic "ipum"
//	0x04 4  coded payload size + 12 (i.e. bytes past the magic in flat layout)
//	0x08 2  width      0x0A 2  height
//	0x0C 4  frame count (repeated at 0x14)
//	0x18 4  unknown small int (5..36)       0x1C 4  1 or 2 (content class)
//	0x20 .. frame table, one {u32 size, u32 endSector} per frame
//	then    each frame's payload, padded up to a 2048-byte sector boundary
//
// Frame i occupies [endSector(i-1)*2048, +size); the first frame starts at the
// first sector past the frame table. Payload ends at its 00 00 01 B0 marker —
// the bytes after it inside `size` are padding and MUST be dropped, or every
// following frame is misaligned by that many bytes.
//
// Usage:
//
//	go run ./cmd/convert_ipum data/extracted/video/ipum/9390.ipum        # -> 9390.ipu
//	go run ./cmd/convert_ipum -mp4 data/extracted/video/ipum/*.ipum      # -> 9390.mp4 (ffmpeg)
//	go run ./cmd/convert_ipum -png -out frames 9390.ipum            # -> frames/9390/%04d.png
//	go run ./cmd/convert_ipum -info data/extracted/video/ipum/*.ipum     # header table only
//
// -mp4/-png shell out to ffmpeg; plain .ipu output needs nothing installed.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const sector = 2048

var endMarker = []byte{0x00, 0x00, 0x01, 0xB0}

type movie struct {
	w, h, frames int
	unk18, class uint32
	payload      []byte // concatenated frames, padding removed
}

// parse splits the sector-aligned container into a flat IPU payload.
func parse(d []byte) (*movie, error) {
	if len(d) < 0x20 || string(d[:4]) != "ipum" {
		return nil, fmt.Errorf("not an ipum file")
	}
	m := &movie{
		w:      int(binary.LittleEndian.Uint16(d[0x08:])),
		h:      int(binary.LittleEndian.Uint16(d[0x0A:])),
		frames: int(binary.LittleEndian.Uint32(d[0x0C:])),
		unk18:  binary.LittleEndian.Uint32(d[0x18:]),
		class:  binary.LittleEndian.Uint32(d[0x1C:]),
	}
	if m.frames <= 0 || m.w <= 0 || m.h <= 0 {
		return nil, fmt.Errorf("bad header: %dx%d %d frames", m.w, m.h, m.frames)
	}
	tableEnd := 0x20 + 8*m.frames
	if tableEnd > len(d) {
		return nil, fmt.Errorf("frame table (%d frames) runs past EOF", m.frames)
	}
	start := (tableEnd + sector - 1) / sector // first frame's sector
	for i := 0; i < m.frames; i++ {
		size := int(binary.LittleEndian.Uint32(d[0x20+8*i:]))
		end := int(binary.LittleEndian.Uint32(d[0x20+8*i+4:]))
		off := start * sector
		if off < 0 || size < 0 || off+size > len(d) {
			return nil, fmt.Errorf("frame %d: [%#x,+%d) past EOF (%d bytes)", i, off, size, len(d))
		}
		f := d[off : off+size]
		k := bytes.Index(f, endMarker)
		if k < 0 {
			return nil, fmt.Errorf("frame %d: no 00 00 01 B0 end marker", i)
		}
		m.payload = append(m.payload, f[:k+4]...)
		start = end
	}
	return m, nil
}

// ipu emits the plain "ipum" stream ffmpeg's demuxer expects: a 16-byte header
// (magic, payload size, w, h, frame count) followed by the coded frames.
func (m *movie) ipu() []byte {
	h := make([]byte, 0x10)
	copy(h, "ipum")
	// +12 = the 0x04..0x0F header fields; the field counts everything past the
	// magic, which is exactly what the original container stores (verified: the
	// container's own 0x04 equals trimmed payload + 12 in all 43 files).
	binary.LittleEndian.PutUint32(h[0x04:], uint32(len(m.payload)+12))
	binary.LittleEndian.PutUint16(h[0x08:], uint16(m.w))
	binary.LittleEndian.PutUint16(h[0x0A:], uint16(m.h))
	binary.LittleEndian.PutUint32(h[0x0C:], uint32(m.frames))
	return append(h, m.payload...)
}

func run(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stderr = os.Stderr
	return c.Run()
}

func main() {
	mp4 := flag.Bool("mp4", false, "also encode an .mp4 (needs ffmpeg on PATH)")
	png := flag.Bool("png", false, "also dump every frame as PNG into <out>/<name>/ (needs ffmpeg)")
	info := flag.Bool("info", false, "print header info only, write nothing")
	out := flag.String("out", ".", "output directory")
	// warning: the container carries no frame rate, so it is a knob, not a guess.
	// 30 matches the 480-frame attract movie against its 16 s of BGM.
	fps := flag.Int("fps", 30, "playback rate for -mp4")
	flag.Parse()
	if *mp4 || *png {
		if _, err := exec.LookPath("ffmpeg"); err != nil {
			log.Fatal("-mp4/-png need ffmpeg on PATH: https://ffmpeg.org/download.html")
		}
	}
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: convert_ipum [-mp4] [-png] [-info] [-out dir] file.ipum...")
		os.Exit(2)
	}

	fail := 0
	for _, p := range flag.Args() {
		d, err := os.ReadFile(p)
		if err == nil {
			err = convert(p, d, *out, *fps, *info, *mp4, *png)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", filepath.Base(p), err)
			fail++
		}
	}
	if fail > 0 {
		os.Exit(1)
	}
}

func convert(p string, d []byte, out string, fps int, info, mp4, png bool) error {
	m, err := parse(d)
	if err != nil {
		return err
	}
	name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	fmt.Printf("%-10s %3dx%-3d %4d frames  unk18=%2d  class %d  %8d B coded\n",
		name, m.w, m.h, m.frames, m.unk18, m.class, len(m.payload))
	if info {
		return nil
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}
	ipu := filepath.Join(out, name+".ipu")
	if err := os.WriteFile(ipu, m.ipu(), 0644); err != nil {
		return err
	}
	if mp4 {
		// yuv420p + even dimensions already hold for every file in the set.
		if err := run("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
			"-r", fmt.Sprint(fps), "-i", ipu, "-c:v", "libx264", "-crf", "16",
			"-pix_fmt", "yuv420p", filepath.Join(out, name+".mp4")); err != nil {
			return fmt.Errorf("ffmpeg mp4: %w", err)
		}
	}
	if png {
		dir := filepath.Join(out, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if err := run("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
			"-i", ipu, filepath.Join(dir, "%04d.png")); err != nil {
			return fmt.Errorf("ffmpeg png: %w", err)
		}
	}
	return nil
}
