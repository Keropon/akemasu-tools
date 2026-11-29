// extract_afs — recursively unpack a (possibly nested) CRI AFS archive to leaf files.
// AFS: "AFS\0" | u32 count | count×{u32 offset,u32 size} | data. Right after the
// entry table sits a metadata pointer {u32 off,u32 size}; when size == count*48 it
// points to the FILENAME TABLE — count × 48-byte records {char name[32]; date;
// u32 size}. We use those names (e.g. song.afs → taiyo/herewego…, voice0.afs →
// harukaa/harukab…) so members come out named, not numbered. Offsets are relative
// to this AFS start. Members may themselves be AFS; leaves are usually CRI ADX
// (0x80 0x00) / AHX (0x80 0x01) audio.
//
//	go run ./cmd/extract_afs <archive.afs> [outroot]
package main

import (
	"github.com/Keropon/akemasu-tools/internal/cli"
	imasout "github.com/Keropon/akemasu-tools/pkg/out"
	"log"

	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func isAFS(f *os.File, off int64) (uint32, bool) {
	h := make([]byte, 8)
	if _, err := f.ReadAt(h, off); err != nil {
		return 0, false
	}
	if string(h[:4]) == "AFS\x00" {
		return binary.LittleEndian.Uint32(h[4:]), true
	}
	return 0, false
}

func leafExt(f *os.File, off int64) string {
	b := make([]byte, 4)
	f.ReadAt(b, off)
	if b[0] == 0x80 {
		if b[1] == 0x00 {
			return "adx"
		}
		if b[1] == 0x01 {
			return "ahx"
		}
	}
	return "bin"
}

var nLeaf int
var nBytes uint64
var extCount = map[string]int{}
var listOnly bool        // -list: print the named tree, don't extract
var manifest [][3]string // {rel-path, size, date} for every named member
var outroot string       // extraction root (package-level so walk can relativize)

// readTable returns the AFS filename-table names + dates (relative to base), or
// (nil,nil) if the archive has no recognizable table (metaSize must == count*48).
// Record = char name[32]; u16 year,mon,day,hour,min,sec; u32 size (48 bytes).
func readTable(f *os.File, base int64, count uint32) (names, dates []string) {
	mp := make([]byte, 8)
	if _, err := f.ReadAt(mp, base+8+int64(count)*8); err != nil {
		return nil, nil
	}
	mo := int64(binary.LittleEndian.Uint32(mp))
	ms := int64(binary.LittleEndian.Uint32(mp[4:]))
	if mo <= 0 || ms != int64(count)*48 {
		return nil, nil
	}
	tbl := make([]byte, ms)
	if _, err := f.ReadAt(tbl, base+mo); err != nil {
		return nil, nil
	}
	names = make([]string, count)
	dates = make([]string, count)
	for i := uint32(0); i < count; i++ {
		rec := tbl[i*48 : i*48+48]
		names[i] = sanitizeName(rec[:32])
		u := func(o int) int { return int(binary.LittleEndian.Uint16(rec[o:])) }
		if y := u(32); y >= 1990 && y < 2100 {
			dates[i] = fmt.Sprintf("%04d-%02d-%02d %02d:%02d:%02d", y, u(34), u(36), u(38), u(40), u(42))
		}
	}
	return names, dates
}

// rel makes a path relative to the extraction root for the manifest.
func rel(p string) string {
	return strings.TrimPrefix(strings.TrimPrefix(p, outroot), string(os.PathSeparator))
}

// sanitizeName trims a 32-byte NUL-padded record to a safe path component.
func sanitizeName(raw []byte) string {
	s := string(raw)
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	s = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < 0x20 {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	return s
}

// walk recurses into nested AFS; writes leaves under outdir/name(.ext).
func walk(f *os.File, base, size int64, outdir, name string, depth int) {
	if depth < 6 {
		if count, ok := isAFS(f, base); ok && count > 0 && count < 100000 {
			toc := make([]byte, count*8)
			f.ReadAt(toc, base+8)
			names, dates := readTable(f, base, count) // nil if no filename table
			if listOnly {
				tag := ""
				if names == nil {
					tag = "  [no filename table]"
				}
				fmt.Printf("%*s%s/  (%d members)%s\n", depth*2, "", name, count, tag)
			}
			for i := uint32(0); i < count; i++ {
				off := int64(binary.LittleEndian.Uint32(toc[i*8:]))
				sz := int64(binary.LittleEndian.Uint32(toc[i*8+4:]))
				if off == 0 || sz == 0 {
					continue
				}
				child := fmt.Sprintf("%03d", i)
				if names != nil && names[i] != "" {
					child = names[i]
				}
				if !listOnly {
					date := ""
					if dates != nil {
						date = dates[i]
					}
					manifest = append(manifest, [3]string{rel(filepath.Join(outdir, name, child)), fmt.Sprint(sz), date})
				}
				walk(f, base+off, sz, filepath.Join(outdir, name), child, depth+1)
			}
			return
		}
	}
	e := leafExt(f, base)
	fname := name
	if !strings.HasSuffix(strings.ToLower(fname), "."+e) {
		fname = name + "." + e // don't double an extension already carried by the name
	}
	nLeaf++
	nBytes += uint64(size)
	extCount[e]++
	if listOnly {
		fmt.Printf("%*s%s  (%d B, %s)\n", depth*2, "", fname, size, e)
		return
	}
	os.MkdirAll(outdir, 0755)
	o, err := os.Create(filepath.Join(outdir, fname))
	if err != nil {
		log.Fatal(err)
	}
	io.Copy(o, io.NewSectionReader(f, base, size))
	o.Close()
}

func main() {
	cli.Usage(1, "usage: extract_afs <archive.afs> [outroot]")
	var args []string
	for _, a := range os.Args[1:] {
		if a == "-list" {
			listOnly = true
		} else {
			args = append(args, a)
		}
	}
	if len(args) < 1 {
		fmt.Println("usage: go run ./cmd/extract_afs [-list] <archive.afs> [outroot]")
		return
	}
	path := args[0]
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	outroot = imasout.Dir("audio")
	if len(args) > 1 {
		outroot = args[1]
	}
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	fi, _ := f.Stat()
	walk(f, 0, fi.Size(), outroot, base, 0)
	if !listOnly && len(manifest) > 0 {
		mpath := filepath.Join(outroot, base+"_manifest.csv")
		w, err := os.Create(mpath)
		if err == nil {
			fmt.Fprintln(w, "path,size,date")
			for _, r := range manifest {
				fmt.Fprintf(w, "%s,%s,%s\n", r[0], r[1], r[2])
			}
			w.Close()
			fmt.Printf("manifest: %s (%d entries)\n", mpath, len(manifest))
		}
	}
	fmt.Printf("%s: %d leaf files, %.1f MB, types %v\n", base, nLeaf, float64(nBytes)/1e6, extCount)
}
