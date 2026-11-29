// encode_script — lossless unpack/repack of iM@S .script dialogue for
// translation. .script is a pure sequential opcode stream (0x80 = opcode escape;
// 0x80 is not a valid SJIS lead byte). No internal offset table, so text length
// may change freely on repack.
//
//	go run ./cmd/encode_script unpack <in.script> <out.txt>
//	go run ./cmd/encode_script pack   <in.txt>     <out.script>
//	go run ./cmd/encode_script check  <dir>        # byte-exact round-trip test
//
// Editable format (per line):
//
//	# <name>            file marker
//	O <op> [arg4hex]    opcode (arg = 2 bytes big-endian, absent for 00/01/0F)
//	T <rawhex> | <jp>   text run: rawhex = original SJIS bytes (lossless), jp = decoded
//	E <english>         translation override for the preceding T (empty = keep jp)
//
// Repack rule: a T emits its English (SJIS-encoded) if the following E is
// non-empty, else the original raw bytes verbatim (guarantees lossless
// round-trip for untranslated lines; SJIS codec isn't perfectly symmetric).
package main

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/japanese"
)

var noArg = map[byte]bool{0x00: true, 0x01: true, 0x0F: true}

// isLead reports whether b is a Shift-JIS (cp932) 2-byte lead byte.
func isLead(b byte) bool { return (b >= 0x81 && b <= 0x9F) || (b >= 0xE0 && b <= 0xFC) }

var sjDec = japanese.ShiftJIS.NewDecoder()
var sjEnc = japanese.ShiftJIS.NewEncoder()

// toFullwidth maps ASCII to its full-width (2-byte SJIS) equivalent. The
// dialogue renderer reads text as 2-byte SJIS only, so single-byte ASCII is
// mis-parsed and skipped — English must be full-width. Translators type normal
// ASCII in E lines; pack widens it. Non-ASCII (already full-width / kana /
// kanji) passes through unchanged.
func toFullwidth(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == ' ':
			b.WriteRune('　') // ideographic (full-width) space
		case r >= '!' && r <= '~':
			b.WriteRune(r + 0xFEE0) // ASCII -> U+FF01..U+FF5E
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// hwLatin maps ASCII 0x20..0x7E to the 2-byte SJIS gaiji code whose font cell
// (0010.bin cells 7255..7349, JIS row 0x6e) now holds an injected half-width
// Latin glyph. English encoded this way rides the proven 2-byte render path, so
// it draws at half width with no renderer/code patch. Codes are the reverse of
// FUN_002e2c48 for that cell block (trail-byte gaps at 0x7f/0xFD+ already applied).
var hwLatin = map[byte][2]byte{
	0x20: {0xe7, 0xb0}, 0x21: {0xe7, 0xb1}, 0x22: {0xe7, 0xb2}, 0x23: {0xe7, 0xb3}, 0x24: {0xe7, 0xb4}, 0x25: {0xe7, 0xb5}, 0x26: {0xe7, 0xb6}, 0x27: {0xe7, 0xb7},
	0x28: {0xe7, 0xb8}, 0x29: {0xe7, 0xb9}, 0x2a: {0xe7, 0xba}, 0x2b: {0xe7, 0xbb}, 0x2c: {0xe7, 0xbc}, 0x2d: {0xe7, 0xbd}, 0x2e: {0xe7, 0xbe}, 0x2f: {0xe7, 0xbf},
	0x30: {0xe7, 0xc0}, 0x31: {0xe7, 0xc1}, 0x32: {0xe7, 0xc2}, 0x33: {0xe7, 0xc3}, 0x34: {0xe7, 0xc4}, 0x35: {0xe7, 0xc5}, 0x36: {0xe7, 0xc6}, 0x37: {0xe7, 0xc7},
	0x38: {0xe7, 0xc8}, 0x39: {0xe7, 0xc9}, 0x3a: {0xe7, 0xca}, 0x3b: {0xe7, 0xcb}, 0x3c: {0xe7, 0xcc}, 0x3d: {0xe7, 0xcd}, 0x3e: {0xe7, 0xce}, 0x3f: {0xe7, 0xcf},
	0x40: {0xe7, 0xd0}, 0x41: {0xe7, 0xd1}, 0x42: {0xe7, 0xd2}, 0x43: {0xe7, 0xd3}, 0x44: {0xe7, 0xd4}, 0x45: {0xe7, 0xd5}, 0x46: {0xe7, 0xd6}, 0x47: {0xe7, 0xd7},
	0x48: {0xe7, 0xd8}, 0x49: {0xe7, 0xd9}, 0x4a: {0xe7, 0xda}, 0x4b: {0xe7, 0xdb}, 0x4c: {0xe7, 0xdc}, 0x4d: {0xe7, 0xdd}, 0x4e: {0xe7, 0xde}, 0x4f: {0xe7, 0xdf},
	0x50: {0xe7, 0xe0}, 0x51: {0xe7, 0xe1}, 0x52: {0xe7, 0xe2}, 0x53: {0xe7, 0xe3}, 0x54: {0xe7, 0xe4}, 0x55: {0xe7, 0xe5}, 0x56: {0xe7, 0xe6}, 0x57: {0xe7, 0xe7},
	0x58: {0xe7, 0xe8}, 0x59: {0xe7, 0xe9}, 0x5a: {0xe7, 0xea}, 0x5b: {0xe7, 0xeb}, 0x5c: {0xe7, 0xec}, 0x5d: {0xe7, 0xed}, 0x5e: {0xe7, 0xee}, 0x5f: {0xe7, 0xef},
	0x60: {0xe7, 0xf0}, 0x61: {0xe7, 0xf1}, 0x62: {0xe7, 0xf2}, 0x63: {0xe7, 0xf3}, 0x64: {0xe7, 0xf4}, 0x65: {0xe7, 0xf5}, 0x66: {0xe7, 0xf6}, 0x67: {0xe7, 0xf7},
	0x68: {0xe7, 0xf8}, 0x69: {0xe7, 0xf9}, 0x6a: {0xe7, 0xfa}, 0x6b: {0xe7, 0xfb}, 0x6c: {0xe7, 0xfc}, 0x6d: {0xe8, 0x40}, 0x6e: {0xe8, 0x41}, 0x6f: {0xe8, 0x42},
	0x70: {0xe8, 0x43}, 0x71: {0xe8, 0x44}, 0x72: {0xe8, 0x45}, 0x73: {0xe8, 0x46}, 0x74: {0xe8, 0x47}, 0x75: {0xe8, 0x48}, 0x76: {0xe8, 0x49}, 0x77: {0xe8, 0x4a},
	0x78: {0xe8, 0x4b}, 0x79: {0xe8, 0x4c}, 0x7a: {0xe8, 0x4d}, 0x7b: {0xe8, 0x4e}, 0x7c: {0xe8, 0x4f}, 0x7d: {0xe8, 0x50}, 0x7e: {0xe8, 0x51},
}

// toHalfwidthLatinBytes encodes English as half-width via hwLatin; any non-ASCII
// run falls back to normal SJIS encoding.
func toHalfwidthLatinBytes(s string) []byte {
	var out []byte
	for _, r := range s {
		if r >= 0x20 && r <= 0x7e {
			c := hwLatin[byte(r)]
			out = append(out, c[0], c[1])
		} else if enc, err := sjEnc.Bytes([]byte(string(r))); err == nil {
			out = append(out, enc...)
		}
	}
	return out
}

func decodeSJIS(b []byte) string {
	s, err := sjDec.Bytes(b)
	if err != nil {
		return strings.ToValidUTF8(string(s), "?")
	}
	return string(s)
}

type tok struct {
	op  int    // -1 = text token
	arg []byte // opcode arg bytes (0 or 2)
	raw []byte // text: original SJIS bytes
}

// tokenize a .script into opcodes + text runs.
func tokenize(d []byte) []tok {
	var out []tok
	i := 0
	var text []byte
	flush := func() {
		if len(text) > 0 {
			out = append(out, tok{op: -1, raw: append([]byte(nil), text...)})
			text = text[:0]
		}
	}
	for i < len(d) {
		b := d[i]
		switch {
		case b == 0x80: // opcode escape — only at a character boundary. NOTE 0x80 is
			// also a valid SJIS trail byte (園 = 89 80); the isLead case below
			// consumes such 2-byte chars atomically so their 0x80 trail never
			// reaches here and is never mistaken for an opcode.
			op := byte(0)
			if i+1 < len(d) {
				op = d[i+1]
			}
			need := 4
			if i+1 >= len(d) || noArg[op] {
				need = 2
			}
			if i+need > len(d) {
				// truncated opcode at EOF: keep the tail bytes as raw text (lossless)
				text = append(text, d[i:]...)
				i = len(d)
				break
			}
			flush()
			t := tok{op: int(op)}
			if !noArg[op] {
				t.arg = d[i+2 : i+4]
			}
			out = append(out, t)
			i += need
		case isLead(b) && i+1 < len(d): // 2-byte SJIS char (trail may be 0x80)
			text = append(text, b, d[i+1])
			i += 2
		default: // ASCII, half-width kana (0xA1-0xDF), lone lead at EOF, etc.
			text = append(text, b)
			i++
		}
	}
	flush()
	return out
}

// serialize tokens back to .script bytes.
func serialize(toks []tok) []byte {
	var b bytes.Buffer
	for _, t := range toks {
		if t.op == -1 {
			b.Write(t.raw)
		} else {
			b.WriteByte(0x80)
			b.WriteByte(byte(t.op))
			b.Write(t.arg)
		}
	}
	return b.Bytes()
}

func unpack(in, out string) {
	d, err := os.ReadFile(in)
	if err != nil {
		log.Fatal(err)
	}
	toks := tokenize(d)
	f, _ := os.Create(out)
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	fmt.Fprintf(w, "# %s\n", filepath.Base(in))
	for _, t := range toks {
		if t.op == -1 {
			fmt.Fprintf(w, "T %s | %s\nE \n", hex.EncodeToString(t.raw), decodeSJIS(t.raw))
		} else if len(t.arg) > 0 {
			fmt.Fprintf(w, "O %02X %s\n", t.op, hex.EncodeToString(t.arg))
		} else {
			fmt.Fprintf(w, "O %02X\n", t.op)
		}
	}
}

func pack(in, out string) {
	f, err := os.Open(in)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	var toks []tok
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var lastText int = -1 // index in toks of the last T token
	for sc.Scan() {
		line := sc.Text()
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		switch line[0] {
		case 'O':
			p := strings.Fields(line)
			op, _ := strconv.ParseUint(p[1], 16, 8)
			t := tok{op: int(op)}
			if len(p) > 2 {
				t.arg, _ = hex.DecodeString(p[2])
			}
			toks = append(toks, t)
			lastText = -1
		case 'T':
			// "T <hex> | <jp>"
			rest := strings.TrimSpace(line[1:])
			h := rest
			if k := strings.IndexByte(rest, '|'); k >= 0 {
				h = strings.TrimSpace(rest[:k])
			}
			raw, _ := hex.DecodeString(h)
			toks = append(toks, tok{op: -1, raw: raw})
			lastText = len(toks) - 1
		case 'E':
			en := strings.TrimSpace(line[1:])
			if en != "" && lastText >= 0 {
				// HWLATIN=1: encode ASCII as our injected half-width Latin (2-byte
				// gaiji codes -> font cells 7255+). Otherwise the dialogue renderer
				// is 2-byte-only, so widen ASCII to full-width SJIS (HALFWIDTH=1
				// skips widening for a raw single-byte encoding).
				if os.Getenv("HWLATIN") != "" {
					toks[lastText].raw = toHalfwidthLatinBytes(en) // half-width English
				} else {
					if os.Getenv("HALFWIDTH") == "" {
						en = toFullwidth(en)
					}
					if enc, err := sjEnc.Bytes([]byte(en)); err == nil {
						toks[lastText].raw = enc // override with translated text
					}
				}
			}
		}
	}
	os.WriteFile(out, serialize(toks), 0o644)
}

// check: round-trip every .script in dir (tokenize -> serialize) byte-exact.
func check(dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.script"))
	sort.Strings(files)
	ok, fail := 0, 0
	for _, fn := range files {
		d, _ := os.ReadFile(fn)
		if bytes.Equal(serialize(tokenize(d)), d) {
			ok++
		} else {
			fail++
			if fail <= 15 {
				fmt.Printf("  MISMATCH %s\n", filepath.Base(fn))
			}
		}
	}
	fmt.Printf("round-trip: %d ok, %d mismatch (of %d)\n", ok, fail, len(files))
}

func main() {
	each := func(inDir, outDir, inExt, outExt string, fn func(a, b string)) {
		os.MkdirAll(outDir, 0o755)
		files, _ := filepath.Glob(filepath.Join(inDir, "*"+inExt))
		sort.Strings(files)
		for _, f := range files {
			base := strings.TrimSuffix(filepath.Base(f), inExt)
			fn(f, filepath.Join(outDir, base+outExt))
		}
		fmt.Printf("%d %s -> %s (%s)\n", len(files), inExt, outDir, outExt)
	}
	switch os.Args[1] {
	case "unpack":
		if fi, _ := os.Stat(os.Args[2]); fi != nil && fi.IsDir() {
			each(os.Args[2], os.Args[3], ".script", ".txt", unpack)
		} else {
			unpack(os.Args[2], os.Args[3])
		}
	case "pack":
		if fi, _ := os.Stat(os.Args[2]); fi != nil && fi.IsDir() {
			each(os.Args[2], os.Args[3], ".txt", ".script", pack)
		} else {
			pack(os.Args[2], os.Args[3])
		}
	case "check":
		check(os.Args[2])
	default:
		fmt.Println("usage: encode_script unpack|pack|check <in> <out>  (in may be a dir)")
	}
}
