// extract_hdd — read the arcade's PS2 HDD image (read-only): the APA partition table,
// and the files on a PFS partition. Formats in pkg/pfs and docs/pfs_format.md.
//
//	extract_hdd [-img data/hdd/idm1.img] parts                 APA partition table
//	extract_hdd [-img ...] [-part IDOLMAIN] ls                  file tree: size, runs, magic
//	extract_hdd [-img ...] [-part IDOLMAIN] [-o DIR] get        copy the whole tree into DIR
//	extract_hdd [-img ...] [-part IDOLMAIN] [-o DIR] get NAME…  only those files, flat into DIR
//
// -o defaults to data/extracted/fs ($IMAS_OUT/fs). Files come out at their real size.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"

	imasout "github.com/Keropon/akemasu-tools/pkg/out"
	"github.com/Keropon/akemasu-tools/pkg/pfs"
)

func main() {
	img := flag.String("img", "data/hdd/idm1.img", "HDD image")
	part := flag.String("part", "IDOLMAIN", "PFS partition")
	out := flag.String("o", imasout.Dir("fs"), "output directory for get")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: extract_hdd [flags] parts | ls | get [NAME...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() < 1 {
		flag.Usage()
		os.Exit(2)
	}
	f, err := os.Open(*img)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	if err := run(f, flag.Arg(0), *part, *out, flag.Args()[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "extract_hdd:", err)
		os.Exit(1)
	}
}

func run(f *os.File, cmd, part, out string, names []string) error {
	if cmd == "parts" {
		return parts(f)
	}
	p, err := pfs.Open(f, part)
	if err != nil {
		return err
	}
	switch cmd {
	case "ls":
		fmt.Printf("%s @ sector %d, zone size %d, %d sub-partitions\n", part, p.Subs[0], p.ZoneSize, len(p.Subs)-1)
		return p.Walk(func(name string, in *pfs.Inode) error {
			if in.IsDir() {
				fmt.Printf("dir  %12s %4s  %s/\n", "", "", name)
				return nil
			}
			mb := make([]byte, 8)
			if len(in.Runs) > 0 {
				f.ReadAt(mb, p.Off(in.Runs[0].Sub, in.Runs[0].Zone))
			}
			fmt.Printf("file %12d %4d  %-24s % X  %q\n", in.Size, len(in.Runs), name, mb, pfs.CStr(mb))
			return nil
		})
	case "get":
		return p.Walk(func(name string, in *pfs.Inode) error {
			dst := filepath.Join(out, filepath.FromSlash(name))
			if len(names) > 0 { // named files only, flat
				if in.IsDir() || !slices.Contains(names, path.Base(name)) {
					return nil
				}
				dst = filepath.Join(out, path.Base(name))
			}
			if in.IsDir() {
				return os.MkdirAll(dst, 0o755)
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			w, err := os.Create(dst)
			if err != nil {
				return err
			}
			defer w.Close()
			fmt.Printf("%12d  %s -> %s\n", in.Size, name, dst)
			return p.Copy(in, w)
		})
	}
	return fmt.Errorf("unknown command %q", cmd)
}

// parts prints the APA chain (circular list of 1 KB partition headers from sector 0).
func parts(r io.ReaderAt) error {
	ps, err := pfs.Chain(r)
	if err != nil {
		return err
	}
	fmt.Printf("%-11s %-22s %-9s %-11s %-9s %-5s %s\n",
		"start_sec", "id", "type", "len_sec", "size", "nsub", "next")
	total := uint64(0)
	for _, p := range ps {
		mb := float64(p.Length) * 512 / (1024 * 1024)
		size := fmt.Sprintf("%.1fMB", mb)
		if mb >= 1024 {
			size = fmt.Sprintf("%.2fGB", mb/1024)
		}
		fmt.Printf("%-11d %-22q %-9s %-11d %-9s %-5d %d\n",
			p.LBA, p.ID, p.TypeName(), p.Length, size, p.NSub, p.Next)
		if p.Type != 0x0001 && p.Type != 0x0000 { // don't count mbr/empty toward data
			total += uint64(p.Length) * 512
		}
	}
	fmt.Printf("\ntotal non-mbr partition bytes: %.2f GB\n", float64(total)/(1024*1024*1024))
	return nil
}
