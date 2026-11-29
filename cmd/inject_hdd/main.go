// inject_hdd — inject an edited file.bin asset (.script, DFS block, …) into the live PS2 HDD image
// (idm1.img) IN PLACE. Assets in file.bin are 0x800-aligned with padding slack,
// so a translated script that fits its 0x800 block needs no container rebuild:
// we overwrite the bytes where file.bin physically lives inside the PFS.
//
// Chain: idm1.img (APA) -> IDOLMAIN/PFS -> file.bin (extent list) -> asset @ off.
//
//	go run ./cmd/inject_hdd map    <fileBinOffHex>
//	go run ./cmd/inject_hdd inject <fileBinOffHex> <orig.script> <new.script>
//	go run ./cmd/inject_hdd verify <fileBinOffHex> <orig>          (read-only)
//
// inject VERIFIES the image currently holds <orig.script> at that spot before
// writing (refuses on mismatch), backs up the original 0x800 block next to
// new.script (.bak), then writes new.script zero-padded to the block boundary.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/Keropon/akemasu-tools/pkg/pfs"
)

const block = 0x800 // asset alignment in file.bin

func at(f *os.File, off int64, n int) []byte {
	b := make([]byte, n)
	if _, err := f.ReadAt(b, off); err != nil && err != io.EOF {
		log.Fatal(err)
	}
	return b
}

// fileRuns returns the runs of the first file called name on IDOLMAIN (in file order).
func fileRuns(f *os.File, name string) (*pfs.FS, []pfs.Run) {
	p, err := pfs.Open(f, "IDOLMAIN")
	if err != nil {
		log.Fatal(err)
	}
	var runs []pfs.Run
	found := false
	p.Walk(func(path string, in *pfs.Inode) error {
		if !found && !in.IsDir() && path[strings.LastIndexByte(path, '/')+1:] == name {
			runs, found = in.Runs, true
		}
		return nil
	})
	if !found {
		log.Fatal("file not found: " + name)
	}
	return p, runs
}

// fileToImg maps a byte offset within file.bin to an absolute image offset,
// walking the run list. Ensures [off,off+n) stays inside one run.
func fileToImg(p *pfs.FS, ex []pfs.Run, off int64, n int64) int64 {
	var acc int64
	for _, x := range ex {
		elen := int64(x.Count) * int64(p.ZoneSize)
		if off < acc+elen {
			if off+n > acc+elen {
				log.Fatal("range crosses extent boundary; refuse")
			}
			return p.Off(x.Sub, x.Zone) + (off - acc)
		}
		acc += elen
	}
	log.Fatal("offset beyond file.bin")
	return 0
}

func main() {
	imgPath := flag.String("img", "data/hdd/idm1.img", "HDD image")
	fileName := flag.String("file", "file.bin", "PFS file holding the assets")
	flag.Parse()
	args := flag.Args()
	if len(args) < 2 {
		fmt.Println("usage: inject_hdd [-img P] map <offHex> | inject <offHex> <orig> <new>")
		return
	}
	var off int64
	fmt.Sscanf(args[1], "%x", &off)

	rw := args[0] == "inject"
	fmode := os.O_RDONLY
	if rw {
		fmode = os.O_RDWR
	}
	f, err := os.OpenFile(*imgPath, fmode, 0)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	p, ex := fileRuns(f, *fileName)

	switch args[0] {
	case "map":
		io := fileToImg(p, ex, off, block)
		fmt.Printf("file.bin @ 0x%X  ->  %s @ 0x%X\n", off, *imgPath, io)
		fmt.Printf("current bytes: % X\n", at(f, io, 16))
	case "verify": // read-only: would inject succeed? (asset at off == <orig>, one extent)
		orig, _ := os.ReadFile(args[2])
		alloc := (int64(len(orig)) + block - 1) / block * block
		imgOff := fileToImg(p, ex, off, alloc)
		if !bytes.Equal(at(f, imgOff, len(orig)), orig) {
			log.Fatal("original bytes not found at this offset")
		}
		fmt.Printf("OK: %s found at img 0x%X, %d bytes in one extent\n", args[2], imgOff, alloc)
	case "inject":
		orig, _ := os.ReadFile(args[2])
		newb, _ := os.ReadFile(args[3])
		// asset's allocated span = original length rounded up to the 0x800 grid
		alloc := (int64(len(orig)) + block - 1) / block * block
		if int64(len(newb)) > alloc {
			log.Fatal(fmt.Sprintf("new script %d bytes > allocated %d; would overwrite next asset", len(newb), alloc))
		}
		imgOff := fileToImg(p, ex, off, alloc)
		// verify: the image currently holds the original script here
		cur := at(f, imgOff, len(orig))
		if !bytes.Equal(cur, orig) {
			fmt.Printf("VERIFY FAILED at img 0x%X\n  want: % X...\n  got:  % X...\n", imgOff, orig[:16], cur[:16])
			log.Fatal("refusing to write: original bytes not found here")
		}
		// backup the whole allocated span for reversibility
		os.WriteFile(args[3]+".bak", at(f, imgOff, int(alloc)), 0o644)
		// build patched span: new script, zero-padded to alloc
		out := make([]byte, alloc)
		copy(out, newb)
		if _, err := f.WriteAt(out, imgOff); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("OK: wrote %d bytes (of %d orig) at img 0x%X (file.bin 0x%X), padded to alloc 0x%X.\n",
			len(newb), len(orig), imgOff, off, alloc)
		fmt.Printf("backup: %s.bak (%d bytes) — restore with WriteAt to undo.\n", args[3], alloc)
	}
}
