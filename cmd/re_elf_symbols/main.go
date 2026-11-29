// Command re_elf_symbols extracts a symbol map from PS2 ELF binaries whose
// function/data symbols are encoded in .gnu.linkonce.* section names
// (GCC -ffunction-sections/-fdata-sections builds, as used by the
// Namco System 246/256 titles). Also dumps plain symtab entries when
// present.
//
// Output: CSV lines  addr,size,name   (addr/size in hex)
package main

import (
	"debug/elf"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
)

type sym struct {
	addr uint64
	size uint64
	name string
}

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: re_elf_symbols <elf> [elf ...]   (writes <elf>.syms.csv next to each)")
	}
	flag.Parse()
	paths := flag.Args()
	if len(paths) == 0 {
		fmt.Fprintln(os.Stderr, "usage: re_elf_symbols <elf> [elf ...]")
		os.Exit(1)
	}
	for _, p := range paths {
		if err := run(p); err != nil {
			fmt.Fprintf(os.Stderr, "error: %s: %v\n", p, err)
			os.Exit(1)
		}
	}
}

func run(path string) error {
	f, err := elf.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	var syms []sym

	// 1. Sections whose names encode symbols (.gnu.linkonce.t.* = code,
	//    .gnu.linkonce.d._vt$X = vtable data, .gnu.linkonce.r.* = rodata)
	for _, s := range f.Sections {
		n := s.Name
		var kind string
		switch {
		case strings.HasPrefix(n, ".gnu.linkonce.t."):
			kind = "T"
		case strings.HasPrefix(n, ".gnu.linkonce.d."):
			kind = "D"
		case strings.HasPrefix(n, ".gnu.linkonce.r."):
			kind = "R"
		default:
			continue
		}
		name := strings.TrimPrefix(n, ".gnu.linkonce.t.")
		name = strings.TrimPrefix(name, ".gnu.linkonce.d.")
		name = strings.TrimPrefix(name, ".gnu.linkonce.r.")
		if name == "" || s.Size == 0 {
			continue
		}
		syms = append(syms, sym{s.Addr, uint64(s.Size), kind + " " + name})
	}

	// 2. Regular symbol table (if the binary isn't stripped)
	if st := f.Symbols; st != nil {
		if tbl, err := f.Symbols(); err == nil {
			for _, s := range tbl {
				if s.Name == "" || s.Value == 0 {
					continue
				}
				syms = append(syms, sym{s.Value, s.Size, s.Name})
			}
		}
	}

	sort.Slice(syms, func(i, j int) bool { return syms[i].addr < syms[j].addr })

	out := os.Stdout
	if flag.NArg() == 1 {
		// write alongside input as <name>.syms.csv
		csv := path + ".syms.csv"
		fh, err := os.Create(csv)
		if err != nil {
			return err
		}
		defer fh.Close()
		out = fh
		fmt.Fprintf(os.Stderr, "wrote %d symbols -> %s\n", len(syms), csv)
	}
	fmt.Fprintf(out, "addr,size,name\n")
	for _, s := range syms {
		fmt.Fprintf(out, "%08x,%x,%s\n", s.addr, s.size, s.name)
	}
	return nil
}
