// Command re_ghidra_rename maps Ghidra's FUN_xxxxxx placeholders in decompiled
// output to the real export names, using the export table fptr offsets
// (from re_iop_modinfo) and the ps2sdk exports.tab order.
//
// Usage: re_ghidra_rename <exports.tab> <decompiled.c> > renamed.c
//
// The export table fptr list (in order) corresponds 1:1 to the
// DECLARE_EXPORT lines in exports.tab (after the table header).
package main

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: re_ghidra_rename <exports.tab> <decompiled.c>")
		os.Exit(1)
	}
	names := readExports(os.Args[1])
	_ = names

	// Build address->name map from a sidecar file "<decompiled>.fptrs"
	// (lines: "0000018C acJvModuleRestart"), produced by re_iop_modinfo -fptr
	// combined with exports.tab. If absent, falls back to no renaming.
	addrName := map[string]string{}
	if b, err := os.ReadFile(os.Args[2] + ".fptrs"); err == nil {
		lines := strings.Split(string(b), "\n")
		for _, ln := range lines {
			f := strings.Fields(ln)
			if len(f) == 2 {
				addrName["FUN_"+strings.ToUpper(f[0])] = f[1]
			}
		}
	} else {
		fmt.Fprintln(os.Stderr, "note: no sidecar", os.Args[2]+".fptrs", "- no renaming")
	}

	re := regexp.MustCompile(`FUN_[0-9a-fA-F]+`)
	sc := bufio.NewScanner(os.Stdin)
	in, err := os.Open(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(1)
	}
	defer in.Close()
	sc = bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		line = re.ReplaceAllStringFunc(line, func(m string) string {
			// Normalize to uppercase for lookup (Ghidra emits lowercase hex)
			if n, ok := addrName[strings.ToUpper(m)]; ok {
				return n
			}
			return m
		})
		fmt.Println(line)
	}
}

// readExports parses DECLARE_EXPORT(name) lines from exports.tab.
func readExports(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var names []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(ln, "DECLARE_EXPORT(") {
			n := strings.TrimPrefix(ln, "DECLARE_EXPORT(")
			n = strings.TrimSuffix(n, ")")
			n = strings.TrimSpace(n)
			if n != "" && !strings.HasPrefix(n, "//") {
				names = append(names, n)
			}
		}
	}
	return names
}

// readFptrs is a placeholder kept for interface clarity.
func readFptrs(path string) []string {
	var out []string
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	_ = b
	return out
}
