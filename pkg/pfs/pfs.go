// Package pfs reads the PS2 HDD layout the game uses: the APA partition chain and the
// PFS file system inside a partition (read-only; formats from ps2sdk iop/hdd/libapa and
// libpfs, checked against the arcade HDD in docs/pfs_format.md).
//
// APA: a chain of 1 KB headers starting at sector 0 {checksum, magic "APA\0", next, prev,
// id[32], passwords, start, length, type u16, flags u16, nsub, created, ...}; a main
// partition lists its sub-partitions (start, length) at +512.
//
// PFS addresses blocks as (sub, zone). The superblock sits at sector 8192 of the main
// partition: zone_size at +16, root (zone u32, sub u16) at +0x20. An inode is one zone
// ("SEGD"): its data[] holds (zone, sub, count) runs, data[0] being the inode itself; past
// 114 entries the list continues in "SEGI" inodes chained through next_segment, 123 entries
// each, again with entry 0 = the descriptor itself. A file is its runs in order, cut to
// size. A directory's data is 512-byte sectors of dentries {inode u32, sub u8, pLen u8,
// aLen u16 (low 12 bits), name}.
package pfs

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

const (
	Sector      = 512
	superSector = 8192
	maxBlocks   = 114 // data[] entries in a SEGD inode
	segiBlocks  = 123 // in a SEGI inode
	modeDir     = 0x1000
)

var le = binary.LittleEndian

// Part is one APA header. Start and Length are in sectors.
type Part struct {
	LBA, Next, Prev, Start, Length uint32
	ID                             string
	Type, Flags                    uint16
	NSub                           uint32
}

// IsSub reports whether the header belongs to a sub-partition of a main one.
func (p Part) IsSub() bool { return p.Flags&1 != 0 }

// TypeName names the APA partition type codes ps2sdk knows.
func (p Part) TypeName() string {
	switch p.Type {
	case 0x0000:
		return "empty"
	case 0x0001:
		return "mbr"
	case 0x0100:
		return "ext(sub)"
	case 0x0101:
		return "pfs"
	case 0x1337:
		return "hdl-game"
	}
	return fmt.Sprintf("0x%04x", p.Type)
}

// Header reads the 1 KB APA header at sector lba.
func Header(r io.ReaderAt, lba uint32) ([]byte, error) {
	h := make([]byte, 1024)
	if _, err := r.ReadAt(h, int64(lba)*Sector); err != nil {
		return nil, err
	}
	if string(h[4:8]) != "APA\x00" {
		return nil, fmt.Errorf("no APA header at sector %d", lba)
	}
	return h, nil
}

// Chain follows the APA chain from sector 0 back around to it.
func Chain(r io.ReaderAt) ([]Part, error) {
	var ps []Part
	for lba := uint32(0); ; {
		h, err := Header(r, lba)
		if err != nil {
			return nil, err
		}
		ps = append(ps, Part{
			LBA: lba, Next: le.Uint32(h[8:]), Prev: le.Uint32(h[12:]), ID: CStr(h[16:48]),
			Start: le.Uint32(h[64:]), Length: le.Uint32(h[68:]),
			Type: le.Uint16(h[72:]), Flags: le.Uint16(h[74:]), NSub: le.Uint32(h[76:]),
		})
		if lba = ps[len(ps)-1].Next; lba == 0 {
			return ps, nil
		}
		if len(ps) > 4096 {
			return nil, fmt.Errorf("APA chain does not return to sector 0")
		}
	}
}

// CStr returns b up to its first NUL.
func CStr(b []byte) string {
	if i := strings.IndexByte(string(b), 0); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

// Run is a span of count zones starting at (sub, zone).
type Run struct{ Zone, Sub, Count uint32 }

type Inode struct {
	Mode uint16
	Size uint64
	Runs []Run
}

func (in *Inode) IsDir() bool { return in.Mode&0xF000 == modeDir }

// FS is a PFS file system on a main APA partition.
type FS struct {
	r        io.ReaderAt
	Subs     []uint32 // start sector of the main partition (0) and each sub-partition
	ZoneSize uint32
}

// Open finds the main partition called name and reads its PFS superblock.
func Open(r io.ReaderAt, name string) (*FS, error) {
	for lba := uint32(0); ; {
		h, err := Header(r, lba)
		if err != nil {
			return nil, err
		}
		if CStr(h[16:48]) == name && le.Uint16(h[74:])&1 == 0 {
			p := &FS{r: r, Subs: []uint32{le.Uint32(h[64:])}}
			for i := uint32(0); i < le.Uint32(h[76:]); i++ {
				p.Subs = append(p.Subs, le.Uint32(h[512+8*i:]))
			}
			sb, err := p.super()
			if err != nil {
				return nil, err
			}
			if le.Uint32(sb) != 0x50465300 {
				return nil, fmt.Errorf("%s: no PFS superblock", name)
			}
			p.ZoneSize = le.Uint32(sb[16:])
			return p, nil
		}
		if lba = le.Uint32(h[8:]); lba == 0 {
			return nil, fmt.Errorf("partition %q not found", name)
		}
	}
}

func (p *FS) super() ([]byte, error) {
	sb := make([]byte, Sector)
	_, err := p.r.ReadAt(sb, int64(p.Subs[0]+superSector)*Sector)
	return sb, err
}

// Off is the image byte offset of zone in sub-partition sub.
func (p *FS) Off(sub, zone uint32) int64 {
	return int64(p.Subs[sub])*Sector + int64(zone)*int64(p.ZoneSize)
}

func (p *FS) readZone(sub, zone uint32, buf []byte) error {
	if int(sub) >= len(p.Subs) {
		return fmt.Errorf("sub-partition %d out of range", sub)
	}
	_, err := p.r.ReadAt(buf, p.Off(sub, zone))
	return err
}

// Inode reads the inode at (sub, zone).
func (p *FS) Inode(sub, zone uint32) (*Inode, error) {
	b := make([]byte, 1024)
	if err := p.readZone(sub, zone, b); err != nil {
		return nil, err
	}
	if le.Uint32(b[4:]) != 0x53454744 { // SEGD
		return nil, fmt.Errorf("no inode at %d/%d", sub, zone)
	}
	// data[] at 0x28 (after checksum, magic, 4 blockinfos), mode at 0x28+114*8
	off := 0x28 + maxBlocks*8
	in := &Inode{Mode: le.Uint16(b[off:]), Size: le.Uint64(b[off+8+24:])}
	ndata := le.Uint32(b[off+8+24+8+4:])
	desc, idx := b, uint32(0)
	for i := uint32(0); i < ndata; i++ {
		if i == maxBlocks || (i > maxBlocks && (i-maxBlocks)%segiBlocks == 0) {
			next := desc[0x10:] // next_segment
			nz, ns := le.Uint32(next), uint32(le.Uint16(next[4:]))
			desc = make([]byte, 1024)
			if err := p.readZone(ns, nz, desc); err != nil {
				return nil, err
			}
			if le.Uint32(desc[4:]) != 0x53454749 { // SEGI
				return nil, fmt.Errorf("broken segment chain at %d/%d", ns, nz)
			}
			idx = 0
		}
		e := desc[0x28+8*idx:]
		if idx != 0 { // entry 0 of each descriptor is the descriptor itself
			in.Runs = append(in.Runs, Run{le.Uint32(e), uint32(le.Uint16(e[4:])), uint32(le.Uint16(e[6:]))})
		}
		idx++
	}
	return in, nil
}

// Copy writes the file's bytes to w.
func (p *FS) Copy(in *Inode, w io.Writer) error {
	left := in.Size
	buf := make([]byte, 0, 1<<20)
	for _, r := range in.Runs {
		for z := uint32(0); z < r.Count && left > 0; {
			n := r.Count - z
			if max := uint32(cap(buf)) / p.ZoneSize; n > max {
				n = max
			}
			chunk := buf[:n*p.ZoneSize]
			if err := p.readZone(r.Sub, r.Zone+z, chunk); err != nil {
				return err
			}
			if uint64(len(chunk)) > left {
				chunk = chunk[:left]
			}
			if _, err := w.Write(chunk); err != nil {
				return err
			}
			left -= uint64(len(chunk))
			z += n
		}
	}
	if left != 0 {
		return fmt.Errorf("file shorter than its size by %d bytes", left)
	}
	return nil
}

type Dentry struct {
	Name      string
	Sub, Zone uint32
}

func (p *FS) ReadDir(in *Inode) ([]Dentry, error) {
	var sb strings.Builder
	if err := p.Copy(in, &sb); err != nil {
		return nil, err
	}
	data := []byte(sb.String())
	var out []Dentry
	for s := 0; s+Sector <= len(data); s += Sector {
		for o := s; o < s+Sector; {
			d := data[o:]
			aLen := int(le.Uint16(d[6:]) & 0xFFF)
			if aLen == 0 {
				break
			}
			if z := le.Uint32(d); z != 0 && d[5] != 0 {
				name := string(d[8 : 8+int(d[5])])
				if name != "." && name != ".." {
					out = append(out, Dentry{name, uint32(d[4]), z})
				}
			}
			o += aLen
		}
	}
	return out, nil
}

// Walk calls fn for every inode, depth first: the root as "", then "/000", "/000/file.bin" ...
func (p *FS) Walk(fn func(path string, in *Inode) error) error {
	sb, err := p.super()
	if err != nil {
		return err
	}
	r := sb[0x20:] // root blockinfo, after magic..num_subs (6 words) and log
	return p.walk(uint32(le.Uint16(r[4:])), le.Uint32(r), "", fn)
}

func (p *FS) walk(sub, zone uint32, path string, fn func(path string, in *Inode) error) error {
	in, err := p.Inode(sub, zone)
	if err != nil {
		return err
	}
	if err := fn(path, in); err != nil {
		return err
	}
	if !in.IsDir() {
		return nil
	}
	ents, err := p.ReadDir(in)
	if err != nil {
		return err
	}
	for _, d := range ents {
		if err := p.walk(d.Sub, d.Zone, path+"/"+d.Name, fn); err != nil {
			return err
		}
	}
	return nil
}
