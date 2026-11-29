package anm

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Every shipped .anm must decode and re-encode byte-identically.
func TestANMRoundTrip(t *testing.T) {
	files, _ := filepath.Glob("../../data/extracted/scene/anm/*.anm")
	if len(files) == 0 {
		t.Skip("no extracted/scene/anm corpus")
	}
	for _, f := range files {
		d, _ := os.ReadFile(f)
		a, err := Decode(d)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		e, err := a.Encode()
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if !bytes.Equal(d, e) {
			i := 0
			for i < len(d) && i < len(e) && d[i] == e[i] {
				i++
			}
			t.Fatalf("%s: mismatch at %#x (len %d vs %d)", f, i, len(d), len(e))
		}
	}
	t.Logf("%d files round-trip", len(files))
}
