// convert_script — turn the game's .script / .script-sup byte streams into something
// readable and greppable, without assuming an opcode's argument width.
//
// Both file types are the same stream: 0x80 is the opcode escape (0x80 is not a valid
// Shift-JIS lead byte, so it cannot occur inside text), the next byte is the opcode, and
// everything up to the following 0x80 is that opcode's payload. Widths are therefore
// *measured*, not assumed — `-census` reports the payload length each opcode actually
// carries across every file, which is how the format gets documented instead of guessed.
//
//	go run ./cmd/convert_script data/extracted/script/8353.script
//	go run ./cmd/convert_script -census data/extracted/script
//	go run ./cmd/convert_script -tsv data/extracted/script > scripts.tsv
//
// -tsv writes one record per line: file, offset, opcode, payload hex, u16 args, text.
// That is the parseable form — grep it, join it against data/extracted/assets_manifest.csv.
//
// .script holds dialogue (docs: text runs, speaker, voice id). .script-sup holds 8-byte
// fixed records and no text at all; both decode with the same rule.
package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/text/encoding/japanese"
)

var sjisDec = japanese.ShiftJIS.NewDecoder()

// chunk is one opcode and the bytes up to the next escape. Text before the first escape
// (or after a text-introducing opcode) lands in the previous chunk's payload.
type chunk struct {
	off     int
	op      byte
	payload []byte
}

func split(d []byte) (lead []byte, out []chunk) {
	i := 0
	for i < len(d) && d[i] != 0x80 {
		i++
	}
	lead = d[:i]
	for i < len(d) {
		c := chunk{off: i}
		i++ // the 0x80
		if i < len(d) {
			c.op = d[i]
			i++
		}
		start := i
		for i < len(d) && d[i] != 0x80 {
			i++
		}
		c.payload = d[start:i]
		// .script-sup pads each of its 4 KB slots — some files with NULs, some with spaces —
		// which would otherwise land on the slot's last opcode as a payload of hundreds of
		// bytes. Trim a long run of either, but never a short one: 0x00 0x00 is a legitimate
		// argument value.
		if len(c.payload) > 8 {
			if pad := c.payload[len(c.payload)-1]; pad == 0x00 || pad == 0x20 {
				e := len(c.payload)
				for e > 0 && c.payload[e-1] == pad {
					e--
				}
				if len(c.payload)-e >= 4 {
					c.payload = c.payload[:e]
				}
			}
		}
		out = append(out, c)
	}
	return lead, out
}

// split a payload into leading u16 arguments and trailing Shift-JIS text. Opcodes mix the
// two — 0x10 is `u16 + speaker name` — so neither "all args" nor "all text" is right.
// Text starts at the first even offset that opens a plausible SJIS run: an ASCII printable
// or a lead byte (0x81-0x9F, 0xE0-0xEF). 0x80 never occurs here, it ended the payload.
func parts(p []byte) ([]int, string) {
	cut := len(p) &^ 1
	for i := 0; i+2 <= len(p); i += 2 {
		b := p[i]
		if (b >= 0x20 && b <= 0x7E) || (b >= 0x81 && b <= 0x9F) || (b >= 0xE0 && b <= 0xEF) {
			cut = i
			break
		}
	}
	var w []int
	for i := 0; i+2 <= cut; i += 2 {
		w = append(w, int(binary.BigEndian.Uint16(p[i:])))
	}
	if cut >= len(p) {
		return w, ""
	}
	s, err := sjisDec.Bytes(p[cut:])
	if err != nil {
		return w, ""
	}
	return w, strings.ToValidUTF8(string(s), "")
}

// files expands each argument: a file stays as is, a directory yields both script types.
// Several arguments are allowed so a census can be taken of one extension at a time.
func files(roots []string, ext string) []string {
	pats := []string{"*.script", "*.script-sup"}
	if ext != "" {
		pats = []string{"*" + ext}
	}
	var out []string
	for _, root := range roots {
		if fi, err := os.Stat(root); err == nil && !fi.IsDir() {
			out = append(out, root)
			continue
		}
		for _, pat := range pats {
			m, _ := filepath.Glob(filepath.Join(root, pat))
			out = append(out, m...)
		}
	}
	sort.Strings(out)
	return out
}

func main() {
	census := flag.Bool("census", false, "opcode/payload-width histogram instead of a dump")
	tsv := flag.Bool("tsv", false, "one tab-separated record per opcode")
	ext := flag.String("ext", "", "restrict a directory scan to one extension, e.g. .script-sup")
	flag.Parse()
	if flag.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: convert_script [-census|-tsv] <file|dir>")
		os.Exit(2)
	}

	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()

	type stat struct {
		n     int
		fileN map[string]bool
		lens  map[int]int
		lo    map[int]int // first u16 seen per position, min
		hi    map[int]int
		texts int
	}
	stats := map[byte]*stat{}

	if *tsv {
		fmt.Fprintln(w, "file\toffset\top\tpayload_hex\targs\ttext")
	}

	for _, fn := range files(flag.Args(), *ext) {
		d, err := os.ReadFile(fn)
		if err != nil {
			fmt.Fprintln(os.Stderr, "convert_script:", err)
			continue
		}
		// .script-sup files are padded to a flat 256 KB with NULs; without trimming, the
		// padding reads as one enormous payload on the last opcode.
		for len(d) > 0 && d[len(d)-1] == 0 {
			d = d[:len(d)-1]
		}
		lead, cs := split(d)
		base := filepath.Base(fn)

		switch {
		case *census:
			for _, c := range cs {
				s := stats[c.op]
				if s == nil {
					s = &stat{fileN: map[string]bool{}, lens: map[int]int{},
						lo: map[int]int{}, hi: map[int]int{}}
					stats[c.op] = s
				}
				s.n++
				s.fileN[base] = true
				s.lens[len(c.payload)]++
				args, t := parts(c.payload)
				if t != "" {
					s.texts++
				}
				for i, v := range args {
					if _, ok := s.lo[i]; !ok || v < s.lo[i] {
						s.lo[i] = v
					}
					if v > s.hi[i] {
						s.hi[i] = v
					}
				}
			}
		case *tsv:
			for _, c := range cs {
				args, t := parts(c.payload)
				var a []string
				for _, v := range args {
					a = append(a, fmt.Sprint(v))
				}
				fmt.Fprintf(w, "%s\t0x%X\t0x%02X\t%X\t%s\t%s\n", base, c.off, c.op,
					c.payload, strings.Join(a, " "), t)
			}
		default:
			fmt.Fprintf(w, "### %s  (%d bytes, %d opcodes)\n", base, len(d), len(cs))
			if _, t := parts(lead); t != "" {
				fmt.Fprintf(w, "         text  %s\n", t)
			}
			for _, c := range cs {
				args, t := parts(c.payload)
				fmt.Fprintf(w, "  %06X op %02X  %-16X", c.off, c.op, c.payload)
				if len(args) > 0 {
					fmt.Fprintf(w, "  %v", args)
				}
				if t != "" {
					fmt.Fprintf(w, "  %s", t)
				}
				fmt.Fprintln(w)
			}
			fmt.Fprintln(w)
		}
	}

	if !*census {
		return
	}
	ops := make([]int, 0, len(stats))
	for op := range stats {
		ops = append(ops, int(op))
	}
	sort.Ints(ops)
	fmt.Fprintf(w, "%-4s %8s %6s  %-22s %s\n", "op", "count", "files", "payload lengths", "u16 ranges / text")
	for _, o := range ops {
		s := stats[byte(o)]
		// the five commonest payload lengths, then how many other lengths exist — the full
		// histogram runs to hundreds of buckets for the text opcodes and says nothing
		var ls []int
		for l := range s.lens {
			ls = append(ls, l)
		}
		sort.Slice(ls, func(i, j int) bool { return s.lens[ls[i]] > s.lens[ls[j]] })
		var lparts []string
		for i, l := range ls {
			if i == 5 {
				lparts = append(lparts, fmt.Sprintf("+%d more", len(ls)-5))
				break
			}
			lparts = append(lparts, fmt.Sprintf("%d:%d", l, s.lens[l]))
		}
		var rparts []string
		for i := 0; i < len(s.lo) && i < 6; i++ { // long payloads are blobs, not arg lists
			rparts = append(rparts, fmt.Sprintf("a%d=%d..%d", i, s.lo[i], s.hi[i]))
		}
		if len(s.lo) > 6 {
			rparts = append(rparts, fmt.Sprintf("…%d positions", len(s.lo)))
		}
		if s.texts > 0 {
			rparts = append(rparts, fmt.Sprintf("text×%d", s.texts))
		}
		fmt.Fprintf(w, "0x%02X %8d %6d  %-22s %s\n", o, s.n, len(s.fileN),
			strings.Join(lparts, " "), strings.Join(rparts, " "))
	}
}
