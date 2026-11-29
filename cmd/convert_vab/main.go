// convert_vab — decode the game's VAB sound banks to WAV.
//
// A `.pbav` file is a PS2 VAB bank header — the magic is "pBAV", which is the
// standard "VABp" with the bytes swapped, which is why these sat misfiled as model
// data for so long. Its sample body is a separate catalog entry at id±1, extracted
// as `.vagbody`: raw SPU-ADPCM with no header of its own. See docs/vab_format.md.
//
// Header layout (little-endian):
//
//	0x00  32 B      VabHdr: "pBAV", u32 ver, u32 id, u32 fsize (= header+body),
//	                u16 rsv(0xEEEE), u16 ps (programs), u16 ts (tones), u16 vs (vags),
//	                u8 mvol, pan, attr1, attr2, u32 rsv
//	0x20  128*16 B  ProgAtr[128] — one per program slot, most unused
//	0x820 ps*512 B  VagAtr[ps][16] — 16 tone slots per declared program, 32 B each
//	then  512 B     u16 vagSizes[256], each = sample length / 8, index 1..vs
//
// So the header is exactly 32 + 2048 + ps*512 + 512 bytes, and the sizes tile the
// body with no gaps — both hold on all 34 banks, which is what makes the id pairing
// provable rather than a guess.
//
// Usage:
//
//	go run ./cmd/convert_vab -info data/extracted/audio/vab/*.pbav
//	go run ./cmd/convert_vab -out data/converted/audio/sfx data/extracted/audio/vab/*.pbav
//
// Output per bank: <id>.vh + <id>.vb (the raw halves, for external PS2 tools) and
// <id>/<nn>.wav, one 16-bit mono WAV per sample.
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// SPU-ADPCM filter coefficients (scaled by 1/64).
var adpcmF0 = [5]float64{0, 60, 115, 98, 122}
var adpcmF1 = [5]float64{0, 0, -52, -55, -60}

// decodeADPCM expands 16-byte SPU blocks: b[0] low nibble = range shift, high nibble
// = filter index, b[1] = loop flags, b[2:16] = 28 signed 4-bit samples, low nibble
// first. Bad shift/filter values are clamped rather than fatal so one corrupt block
// cannot lose the rest of a sample.
func decodeADPCM(b []byte) []int16 {
	out := make([]int16, 0, len(b)/16*28)
	var s1, s2 float64
	for i := 0; i+16 <= len(b); i += 16 {
		shift, filt := b[i]&0xF, b[i]>>4
		if shift > 12 {
			shift = 9
		}
		if filt > 4 {
			filt = 0
		}
		for j := 0; j < 14; j++ {
			for k := 0; k < 2; k++ {
				n := (b[i+2+j] >> (4 * uint(k))) & 0xF
				// <<12 into an int16 sign-extends the 4-bit sample for free
				v := float64(int16(uint16(n)<<12)) / float64(int32(1)<<shift)
				v += s1*adpcmF0[filt]/64 + s2*adpcmF1[filt]/64
				s2, s1 = s1, v
				switch {
				case v > 32767:
					v = 32767
				case v < -32768:
					v = -32768
				}
				out = append(out, int16(v))
			}
		}
	}
	return out
}

func wav(samples []int16, rate int) []byte {
	n := len(samples) * 2
	w := make([]byte, 0, 44+n)
	w = append(w, "RIFF"...)
	w = binary.LittleEndian.AppendUint32(w, uint32(36+n))
	w = append(w, "WAVEfmt "...)
	w = binary.LittleEndian.AppendUint32(w, 16)
	w = binary.LittleEndian.AppendUint16(w, 1) // PCM
	w = binary.LittleEndian.AppendUint16(w, 1) // mono
	w = binary.LittleEndian.AppendUint32(w, uint32(rate))
	w = binary.LittleEndian.AppendUint32(w, uint32(rate*2))
	w = binary.LittleEndian.AppendUint16(w, 2)
	w = binary.LittleEndian.AppendUint16(w, 16)
	w = append(w, "data"...)
	w = binary.LittleEndian.AppendUint32(w, uint32(n))
	for _, s := range samples {
		w = binary.LittleEndian.AppendUint16(w, uint16(s))
	}
	return w
}

type bank struct {
	id, ps, ts, vs int
	hdr, body      []byte
	sizes          []int // per vag, index 0 = vag 1
	center, shift  []int // first tone referencing each vag, -1 if none
}

// findBody locates the `.vagbody` for a header. The body is at id±1 and is confirmed
// by the header's own fsize field, so a wrong neighbour can never be picked up.
func findBody(dir string, id int, hdrLen, fsize int) (string, []byte, error) {
	for _, c := range []int{id - 1, id + 1} {
		p := filepath.Join(dir, fmt.Sprintf("%04d.vagbody", c))
		b, err := os.ReadFile(p)
		if err == nil && hdrLen+len(b) == fsize {
			return p, b, nil
		}
	}
	return "", nil, fmt.Errorf("no .vagbody at id %d or %d summing with the header to fsize %d", id-1, id+1, fsize)
}

func parse(path string) (*bank, error) {
	h, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(h) < 0x820 || string(h[:4]) != "pBAV" {
		return nil, fmt.Errorf("not a pBAV header")
	}
	id, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(path), ".pbav"))
	if err != nil {
		return nil, fmt.Errorf("filename is not a game-id: %w", err)
	}
	b := &bank{
		id:  id,
		ps:  int(binary.LittleEndian.Uint16(h[0x12:])),
		ts:  int(binary.LittleEndian.Uint16(h[0x14:])),
		vs:  int(binary.LittleEndian.Uint16(h[0x16:])),
		hdr: h,
	}
	fsize := int(binary.LittleEndian.Uint32(h[0x0C:]))
	if want := 32 + 2048 + b.ps*512 + 512; want != len(h) {
		return nil, fmt.Errorf("header size %d, expected %d for ps=%d", len(h), want, b.ps)
	}
	_, body, err := findBody(filepath.Dir(path), id, len(h), fsize)
	if err != nil {
		return nil, err
	}
	b.body = body

	// vag size table: entries are length/8, index 0 unused (vag refs are 1-based)
	off := 0x20 + 2048 + b.ps*512
	total := 0
	for i := 1; i <= b.vs; i++ {
		s := int(binary.LittleEndian.Uint16(h[off+i*2:])) * 8
		b.sizes = append(b.sizes, s)
		total += s
	}
	if total != len(body) {
		return nil, fmt.Errorf("vag sizes total %d but body is %d bytes", total, len(body))
	}

	// First tone referencing each vag supplies its unity key / fine tune.
	b.center = make([]int, b.vs)
	b.shift = make([]int, b.vs)
	for i := range b.center {
		b.center[i], b.shift[i] = -1, -1
	}
	for p := 0; p < b.ps; p++ {
		for t := 0; t < 16; t++ {
			o := 0x20 + 2048 + p*512 + t*32
			v := int(int16(binary.LittleEndian.Uint16(h[o+22:]))) // VagAtr.vag
			if v >= 1 && v <= b.vs && b.center[v-1] < 0 {
				b.center[v-1] = int(h[o+4]) // center
				b.shift[v-1] = int(h[o+5])  // shift
			}
		}
	}
	return b, nil
}

func main() {
	out := flag.String("out", "data/converted/audio/wav/sfx", "output directory")
	info := flag.Bool("info", false, "print bank info only, write nothing")
	// warning: 44100 is not a guess — the SPU plays a sample at its recorded rate
	// when pitch is 1.0, which is 44100 Hz. The tone's center/shift only matter once
	// you are transposing to a MIDI note, which a raw dump is not doing.
	rate := flag.Int("rate", 44100, "WAV sample rate")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: convert_vab [-info] [-out dir] [-rate hz] file.pbav...")
		os.Exit(2)
	}

	banks, wavs, fail := 0, 0, 0
	for _, p := range flag.Args() {
		b, err := parse(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", filepath.Base(p), err)
			fail++
			continue
		}
		banks++
		fmt.Printf("%04d  ps=%-2d ts=%-3d vags=%-3d hdr=%-5d body=%-8d tiles-exactly\n",
			b.id, b.ps, b.ts, b.vs, len(b.hdr), len(b.body))
		if *info {
			for i, s := range b.sizes {
				fmt.Printf("        vag %2d  %8d B  %7d samples  center=%-4d shift=%d\n",
					i+1, s, s/16*28, b.center[i], b.shift[i])
			}
			continue
		}
		if err := write(b, *out, *rate, &wavs); err != nil {
			fmt.Fprintf(os.Stderr, "%04d: %v\n", b.id, err)
			fail++
		}
	}
	fmt.Printf("\n%d banks, %d WAVs, %d failed\n", banks, wavs, fail)
	if fail > 0 {
		os.Exit(1)
	}
}

func write(b *bank, out string, rate int, wavs *int) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	// Raw halves under the names external PS2 tooling expects. data/extracted/ keeps the
	// original .pbav/.vagbody bytes; these are the same bytes under working names.
	base := filepath.Join(out, fmt.Sprintf("%04d", b.id))
	if err := os.WriteFile(base+".vh", b.hdr, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(base+".vb", b.body, 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	pos := 0
	for i, s := range b.sizes {
		pcm := decodeADPCM(b.body[pos : pos+s])
		pos += s
		f := filepath.Join(base, fmt.Sprintf("%02d.wav", i+1))
		if err := os.WriteFile(f, wav(pcm, rate), 0o644); err != nil {
			return err
		}
		*wavs++
	}
	return nil
}
