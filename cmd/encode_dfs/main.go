// encode_dfs — (de)compress DFS blocks, and find a block in file.bin. The game stores
// POM/MDL/etc assets LZSS-compressed inside DFS blocks; this packs a raw asset into a
// block and unpacks one back. Codec is the game's own LZSS (pkg/lzss, decompressor
// FUN @0x2de398, see docs/pom_notes.md).
//
// DFS block: "DFS\x01" | u32 runtimeSize | u32 blockSize | LZSS stream@0x0C.
// On-disk the block is padded to align(blockSize,0x800); the game reads blockSize.
//
// pack uses an exact optimal parse (beats the game's own ratio) and self-checks by
// decompressing its output. locate matches by CONTENT (the DFS↔game-id numbering does
// not align): it prints "<fileBinOffHex> <blockSizeHex>" to stdout for the repack
// pipeline and writes the original compressed block so inject_hdd can verify it.
//
//	go run ./cmd/encode_dfs pack   <in.asset> <out.dfs>
//	go run ./cmd/encode_dfs unpack <in.dfs>   <out.asset>
//	go run ./cmd/encode_dfs locate <file.bin> <asset.pom> <out-orig.dfs>
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"

	"github.com/Keropon/akemasu-tools/pkg/lzss"
)

func main() {
	if len(os.Args) < 4 || (os.Args[1] == "locate" && len(os.Args) < 5) {
		fmt.Fprintln(os.Stderr, "usage: encode_dfs pack <in.asset> <out.dfs> | unpack <in.dfs> <out.asset> | locate <file.bin> <asset.pom> <out-orig.dfs>")
		os.Exit(1)
	}
	in, err := os.ReadFile(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "read:", err)
		os.Exit(1)
	}
	switch os.Args[1] {
	case "pack":
		blk := lzss.Pack(in)
		if !bytes.Equal(lzss.Decompress(blk), in) {
			fmt.Println("SELF-CHECK FAILED: block does not round-trip")
			os.Exit(1)
		}
		write(os.Args[3], blk)
		fmt.Printf("packed %d -> block 0x%X (%d), slot align0x800=0x%X, roundtrip OK\n",
			len(in), len(blk), len(blk), (len(blk)+0x7ff)&^0x7ff)
	case "unpack":
		out := lzss.Decompress(in)
		write(os.Args[3], out)
		fmt.Printf("unpacked block %d -> %d bytes\n", len(in), len(out))
	case "locate":
		locate(in, os.Args[3], os.Args[4])
	default:
		fmt.Fprintln(os.Stderr, "unknown mode:", os.Args[1])
		os.Exit(1)
	}
}

func write(path string, b []byte) {
	if err := os.WriteFile(path, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(1)
	}
}

func locate(fb []byte, assetPath, outPath string) {
	target, err := os.ReadFile(assetPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "read asset:", err)
		os.Exit(1)
	}
	magic := []byte{'D', 'F', 'S', 1}
	for i := 0; i+12 <= len(fb); {
		j := bytes.Index(fb[i:], magic)
		if j < 0 {
			break
		}
		off := i + j
		i = off + 4
		if off+12 > len(fb) {
			break
		}
		rt := int(binary.LittleEndian.Uint32(fb[off+4:]))
		bs := int(binary.LittleEndian.Uint32(fb[off+8:]))
		if bs < 12 || bs > 4_000_000 || off+bs > len(fb) || rt != len(target) {
			continue
		}
		if bytes.Equal(lzss.Decompress(fb[off:off+bs]), target) {
			write(outPath, fb[off:off+bs])
			fmt.Fprintf(os.Stderr, "located %s at file.bin 0x%X, blockSize 0x%X (slot 0x%X)\n",
				assetPath, off, bs, (bs+0x7ff)&^0x7ff)
			fmt.Printf("%X %X\n", off, bs) // machine-readable for the pipeline
			return
		}
	}
	fmt.Fprintln(os.Stderr, "NOT FOUND: no DFS block decompresses to", assetPath)
	os.Exit(1)
}
