package pfs

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type mem []byte

func (m mem) ReadAt(b []byte, off int64) (int, error) { return copy(b, m[off:]), nil }

func TestChain(t *testing.T) {
	disk := make(mem, 4096*Sector)
	hdr := func(lba, next uint32, id string, typ, flags uint16) {
		h := disk[lba*Sector:]
		copy(h[4:], "APA\x00")
		le.PutUint32(h[8:], next)
		copy(h[16:48], id)
		le.PutUint32(h[64:], lba)
		le.PutUint32(h[68:], 1024)
		le.PutUint16(h[72:], typ)
		le.PutUint16(h[74:], flags)
	}
	hdr(0, 1024, "__mbr", 0x0001, 0)
	hdr(1024, 2048, "IDOLMAIN", 0x0100, 0)
	hdr(2048, 0, "", 0x0100, 1)
	ps, err := Chain(disk)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 3 || ps[1].ID != "IDOLMAIN" || ps[1].IsSub() || !ps[2].IsSub() || ps[0].TypeName() != "mbr" {
		t.Fatalf("chain %+v", ps)
	}
	if _, err := Open(disk, "NOPE"); err == nil {
		t.Fatal("Open found a missing partition")
	}
}

// PFS_IMG=<idm1.img> go test ./pkg/pfs checks a real arcade HDD image.
func TestArcadeImage(t *testing.T) {
	path := os.Getenv("PFS_IMG")
	if path == "" {
		t.Skip("set PFS_IMG to an arcade HDD image")
	}
	if !filepath.IsAbs(path) { // relative to the repo root, like the tools
		path = filepath.Join("..", "..", path)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p, err := Open(f, "IDOLMAIN")
	if err != nil {
		t.Fatal(err)
	}
	var bin *Inode
	p.Walk(func(path string, in *Inode) error {
		if path == "/000/file.bin" {
			bin = in
		}
		return nil
	})
	if bin == nil || bin.Size != 1234294784 || len(bin.Runs) != 4 {
		t.Fatalf("file.bin = %+v", bin)
	}
	magic := make([]byte, 6)
	f.ReadAt(magic, p.Off(bin.Runs[0].Sub, bin.Runs[0].Zone))
	if !bytes.Equal(magic, []byte("IDM0-A")) {
		t.Fatalf("file.bin starts %q", magic)
	}
}
