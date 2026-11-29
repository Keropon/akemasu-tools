// Command re_iop_modinfo parses PlayStation 2 IOP module ELFs (the Namco System
// 246/256 "IDX" drivers) and prints their module info, export tables and
// import tables.
//
// The Namco arcade IOP modules use a custom .iopmod layout (name at the END
// of the section, u32 fields) which differs from the standard Sony layout.
package main

import (
	"debug/elf"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"strings"
)

type modinfo struct {
	ModEnd   uint32 // end address of module image
	Entry    uint32 // entry point address
	GP       uint32 // gp register value
	TextSize uint32 // size of .text (rodata follows at text end)
	ExpTop   uint32 // address of export table (points into .text area)
	Field6   uint32 // unknown (boot table offset? flags?)
	Version  uint8
	Flags    uint8
	LibName  string // export library name (null-terminated, at end of section)
}

func parseModinfo(data []byte) modinfo {
	m := modinfo{}
	if len(data) >= 0x18 {
		m.ModEnd = binary.LittleEndian.Uint32(data[0x00:])
		m.Entry = binary.LittleEndian.Uint32(data[0x04:])
		m.GP = binary.LittleEndian.Uint32(data[0x08:])
		m.TextSize = binary.LittleEndian.Uint32(data[0x0C:])
		m.ExpTop = binary.LittleEndian.Uint32(data[0x10:])
		m.Field6 = binary.LittleEndian.Uint32(data[0x14:])
		m.Version = data[0x18]
		m.Flags = data[0x19]
	}
	if len(data) > 0x1A {
		rest := data[0x1A:]
		if i := strings.IndexByte(string(rest), 0); i >= 0 {
			rest = rest[:i]
		}
		m.LibName = strings.TrimSpace(string(rest))
	}
	return m
}

// addrToFileOffset maps a runtime address to the file offset of the byte at
// that address, using the ELF section table.
func addrToFileOffset(f *elf.File, addr uint32) (int64, bool) {
	for _, s := range f.Sections {
		if s.Type == elf.SHT_NOBITS || s.Size == 0 {
			continue
		}
		start := uint32(s.Addr)
		end := start + uint32(s.Size)
		if addr >= start && addr < end {
			return int64(s.Offset + uint64(addr-start)), true
		}
	}
	return 0, false
}

func main() {
	flag.Usage = func() { fmt.Fprintln(os.Stderr, "usage: re_iop_modinfo <module.elf> [module.elf ...]") }
	flag.Parse()
	paths := flag.Args()
	if len(paths) == 0 {
		fmt.Fprintln(os.Stderr, "usage: re_iop_modinfo <module.elf> [module.elf ...]")
		os.Exit(1)
	}
	for _, p := range paths {
		if err := analyze(p); err != nil {
			fmt.Fprintf(os.Stderr, "error: %s: %v\n", p, err)
		}
	}
}

func getSection(f *elf.File, name string) *elf.Section {
	for _, s := range f.Sections {
		if s.Name == name {
			return s
		}
	}
	return nil
}

func analyze(path string) error {
	f, err := elf.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	fmt.Printf("\n%s\n", strings.Repeat("=", 70))
	fmt.Printf("FILE: %s\n", path)

	var modSec *elf.Section
	for _, s := range f.Sections {
		if s.Name == ".iopmod" {
			modSec = s
			break
		}
	}
	if modSec == nil {
		fmt.Println("  (no .iopmod section - not an IOP module)")
		return nil
	}
	data, err := modSec.Data()
	if err != nil {
		return err
	}
	mi := parseModinfo(data)
	fmt.Printf("  Module       : %s  v%d.%d\n", mi.LibName, mi.Version, mi.Flags)
	fmt.Printf("  Entry        : 0x%08X   GP: 0x%08X\n", mi.Entry, mi.GP)
	fmt.Printf("  ModEnd       : 0x%08X   TextSize: 0x%X\n", mi.ModEnd, mi.TextSize)
	fmt.Printf("  Export table : @ 0x%08X   field6: 0x%X\n", mi.ExpTop, mi.Field6)

	// Dump raw export table area (offset table + function offset list).
	if off, ok := addrToFileOffset(f, mi.ExpTop); ok {
		rd, err := os.Open(path)
		if err == nil {
			buf := make([]byte, 0x80)
			rd.ReadAt(buf, off)
			rd.Close()
			fmt.Printf("  Export table raw @ file 0x%X:\n", off)
			for i := 0; i < len(buf); i += 16 {
				fmt.Printf("    %04X  %x\n", i, buf[i:i+16])
			}
		}
	}

	// Parse the export table at the start of .text:
	// struct irx_export_table { u32 magic(0x41C00000); u32 next;
	//   u16 version; u16 mode; u8 name[8]; u32 fptrs[]; } (terminated by 0)
	if txt := getSection(f, ".text"); txt != nil {
		if d, err := txt.Data(); err == nil && len(d) >= 16 {
			magic := binary.LittleEndian.Uint32(d[0:4])
			if magic == 0x41C00000 {
				ver := binary.LittleEndian.Uint16(d[8:10])
				mode := binary.LittleEndian.Uint16(d[10:12])
				name := strings.TrimRight(string(d[12:20]), "\x00")
				fmt.Printf("  Export table: '%s' v%d.%d mode=0x%x\n",
					name, ver>>8, ver&0xFF, mode)
				for i := 20; i+4 <= len(d); i += 4 {
					fp := binary.LittleEndian.Uint32(d[i : i+4])
					if fp == 0 {
						break
					}
					fmt.Printf("    fptr[%02d] = 0x%08X\n", (i-20)/4, fp)
				}
			}
		}
	}

	// Section map
	fmt.Println("  Sections:")
	for _, s := range f.Sections {
		if s.Type == elf.SHT_NOBITS || s.Size == 0 {
			continue
		}
		fmt.Printf("    %-12s addr=0x%08X size=0x%X\n", s.Name, s.Addr, s.Size)
	}

	// Library-looking strings (module names, import/export names)
	fmt.Println("  Strings:")
	seen := map[string]bool{}
	for _, s := range f.Sections {
		if s.Type != elf.SHT_PROGBITS || s.Size == 0 {
			continue
		}
		d, err := s.Data()
		if err != nil {
			continue
		}
		for _, tok := range strings.FieldsFunc(string(d), func(r rune) bool {
			return r < 0x20 || r > 0x7E
		}) {
			if len(tok) >= 3 && !seen[tok] {
				seen[tok] = true
				fmt.Printf("    %s\n", tok)
			}
		}
	}
	return nil
}
