package lzss

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"os"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, data := range [][]byte{
		{},
		[]byte("a"),
		bytes.Repeat([]byte("akemasu "), 2000),
		make([]byte, 10000), // zeros: matches into the pre-zeroed ring
	} {
		if got := Decompress(Pack(data)); !bytes.Equal(got, data) {
			t.Fatalf("round trip of %d bytes gave %d", len(data), len(got))
		}
	}
	noise := make([]byte, 50000)
	rng.Read(noise)
	if !bytes.Equal(Decompress(Pack(noise)), noise) {
		t.Fatal("round trip of noise")
	}
}

// Every DFS block in the extracted file.bin expands to its header's runtime size.
func TestFileBin(t *testing.T) {
	fb, err := os.ReadFile("../../data/extracted/fs/file.bin")
	if err != nil {
		t.Skip("no data/extracted/fs/file.bin")
	}
	n := 0
	for i := 0; ; {
		j := bytes.Index(fb[i:], []byte("DFS\x01"))
		if j < 0 {
			break
		}
		off := i + j
		i = off + 4
		rt := int(binary.LittleEndian.Uint32(fb[off+4:]))
		bs := int(binary.LittleEndian.Uint32(fb[off+8:]))
		if bs < 12 || off+bs > len(fb) || rt > 16<<20 {
			continue // "DFS\x01" inside some other asset
		}
		if got := len(Decompress(fb[off : off+bs])); got != rt {
			t.Fatalf("block at 0x%X: %d bytes, header says %d", off, got, rt)
		}
		n++
	}
	if n < 1000 {
		t.Fatalf("only %d DFS blocks found", n)
	}
	t.Logf("%d blocks", n)
}
