// verify_dumps — preservation checksums. Hashes the extracted filesystem
// containers (and/or dongles) and identifies which HDD version the user has by
// matching each SHA-256 against known_versions.json. Writes manifest.json next
// to the scanned files so a dump can be fingerprinted and compared later.
//
//	go run ./cmd/verify_dumps -dir data/extracted/fs
//	go run ./cmd/verify_dumps -dir "$AKEMASU_DATA/dongles"
//
// Preservation is the point: an UNKNOWN hash means this dump differs from every
// recorded version — inspect it, then add its hashes to known_versions.json.
package main

import (
	imasout "github.com/Keropon/akemasu-tools/pkg/out"

	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

type entry struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func hashFile(p string) (entry, error) {
	f, err := os.Open(p)
	if err != nil {
		return entry{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return entry{}, err
	}
	return entry{n, hex.EncodeToString(h.Sum(nil))}, nil
}

func main() {
	dir := flag.String("dir", imasout.Dir("fs"), "directory of files to fingerprint")
	knownPath := flag.String("known", "cmd/verify_dumps/known_versions.json", "sha256 -> version label map")
	recurse := flag.Bool("r", false, "recurse into subdirectories")
	flag.Parse()

	// collect files
	var files []string
	if *recurse {
		filepath.WalkDir(*dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && d.Name() != "manifest.json" {
				files = append(files, p)
			}
			return nil
		})
	} else {
		es, err := os.ReadDir(*dir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "read dir:", err)
			os.Exit(1)
		}
		for _, e := range es {
			if !e.IsDir() && e.Name() != "manifest.json" {
				files = append(files, filepath.Join(*dir, e.Name()))
			}
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		fmt.Printf("no files in %s — extract the filesystem containers first (stage 1)\n", *dir)
		return
	}

	// known versions: sha256 -> label
	known := map[string]string{}
	if b, err := os.ReadFile(*knownPath); err == nil {
		json.Unmarshal(b, &known)
	}

	manifest := map[string]entry{}
	unknown := 0
	fmt.Printf("%-26s %-14s %-12s %s\n", "file", "size", "sha256[:12]", "identified")
	for _, p := range files {
		e, err := hashFile(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, "hash", p, err)
			continue
		}
		name := filepath.Base(p)
		manifest[name] = e
		label, ok := known[e.SHA256]
		if !ok {
			label = "UNKNOWN — new/modified dump"
			unknown++
		}
		fmt.Printf("%-26s %-14d %-12s %s\n", name, e.Size, e.SHA256[:12], label)
	}

	// write manifest next to scanned files
	out := filepath.Join(*dir, "manifest.json")
	b, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(out, b, 0644)
	fmt.Printf("\nwrote %s (%d files)\n", out, len(manifest))
	if unknown > 0 {
		fmt.Printf("⚠ %d file(s) UNKNOWN. If this is a legit dump, add their hashes to %s\n", unknown, *knownPath)
	} else {
		fmt.Println("✓ all files match a known version")
	}
}
