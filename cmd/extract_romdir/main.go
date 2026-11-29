// Command extract_romdir lists, extracts and packs PS2 ROMDIR images (IOPRP images,
// the dongle's ACLOAD, and the BIOS ROM itself).
//
//	extract_romdir list    <image>
//	extract_romdir extract <image> <outdir>
//	extract_romdir pack    <outimage> <file>...   (files in order; RESET/ROMDIR/EXTINFO are generated)
//
// Format: 16-byte entries {name[10], ext_info_size u16, size u32}, starting
// with RESET; the ROMDIR entry's size is the table length; EXTINFO holds the
// per-entry extended info (dates, versions, comments) whose per-entry sizes
// are the u16 at +10. Data follows the table, each file 16-byte aligned.
package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type entry struct {
	name    string
	extSize uint16
	size    uint32
	off     uint32 // absolute offset of the data in the image
}

func parse(img []byte) ([]entry, error) {
	// The directory may not start at 0 in a raw BIOS dump; locate "RESET".
	start := -1
	for i := 0; i+16 <= len(img) && i < 0x100000; i += 16 {
		if string(img[i:i+5]) == "RESET" && img[i+5] == 0 {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("no RESET entry found")
	}
	var es []entry
	off := uint32(0) // file data starts at image offset 0 (RESET code), not at the directory
	for p := start; p+16 <= len(img); p += 16 {
		e := img[p : p+16]
		name := strings.TrimRight(string(e[0:10]), "\x00 ")
		if name == "" {
			break
		}
		ent := entry{name: name, extSize: binary.LittleEndian.Uint16(e[10:12]), size: binary.LittleEndian.Uint32(e[12:16]), off: off}
		es = append(es, ent)
		off += (ent.size + 15) &^ 15
	}
	return es, nil
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: extract_romdir list|extract|pack ...")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "list":
		img := must(os.ReadFile(os.Args[2]))
		es, err := parse(img)
		check(err)
		for _, e := range es {
			fmt.Printf("  %-10s off=%08x size=%08x (%d)\n", e.name, e.off, e.size, e.size)
		}
	case "extract":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: extract_romdir extract <image> <outdir>")
			os.Exit(2)
		}
		img := must(os.ReadFile(os.Args[2]))
		es, err := parse(img)
		check(err)
		check(os.MkdirAll(os.Args[3], 0o755))
		for _, e := range es {
			if e.size == 0 || int(e.off+e.size) > len(img) {
				continue
			}
			check(os.WriteFile(filepath.Join(os.Args[3], e.name), img[e.off:e.off+e.size], 0o644))
		}
		fmt.Printf("extracted %d entries to %s\n", len(es), os.Args[3])
	case "pack":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: extract_romdir pack <outimage> <file>...")
			os.Exit(2)
		}
		files := os.Args[3:]
		// entries: RESET, ROMDIR, EXTINFO, then the files
		n := 3 + len(files) + 1 // +1 zero terminator
		dir := make([]byte, n*16)
		ext := []byte{}
		put := func(i int, name string, extSize uint16, size uint32) {
			copy(dir[i*16:i*16+10], name)
			binary.LittleEndian.PutUint16(dir[i*16+10:], extSize)
			binary.LittleEndian.PutUint32(dir[i*16+12:], size)
		}
		// Minimal EXTINFO: one "version" record per file is optional; keep it empty
		// (type/size fields zero) — UDNL and ROMDRV only need names and sizes.
		put(0, "RESET", 0, 0)
		put(1, "ROMDIR", 0, uint32(len(dir)))
		put(2, "EXTINFO", 0, uint32(len(ext)))
		var blobs [][]byte
		for i, f := range files {
			b := must(os.ReadFile(f))
			blobs = append(blobs, b)
			put(3+i, strings.ToUpper(filepath.Base(f)), 0, uint32(len(b)))
		}
		out := append([]byte{}, dir...)
		out = pad16(out)
		out = pad16(append(out, ext...))
		for _, b := range blobs {
			out = pad16(append(out, b...))
		}
		check(os.WriteFile(os.Args[2], out, 0o644))
		fmt.Printf("wrote %s (%d bytes, %d files)\n", os.Args[2], len(out), len(files))
	default:
		fmt.Fprintln(os.Stderr, "unknown command", os.Args[1])
		os.Exit(2)
	}
}

func pad16(b []byte) []byte {
	for len(b)%16 != 0 {
		b = append(b, 0)
	}
	return b
}

func must(b []byte, err error) []byte { check(err); return b }
func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
