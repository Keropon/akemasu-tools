// Package cli is the argument handling shared by the tools that take positional
// arguments: -h prints the usage, too few arguments print it and fail.
package cli

import (
	"fmt"
	"os"
	"strings"
)

// Usage checks os.Args: on -h/-help/--help it prints usage and exits 0; with fewer
// than min positional arguments it prints usage and exits 2.
func Usage(min int, usage string) {
	usage = strings.TrimSpace(usage) + "\n"
	n := 0
	for _, a := range os.Args[1:] {
		switch a {
		case "-h", "-help", "--help":
			fmt.Print(usage)
			os.Exit(0)
		}
		if !strings.HasPrefix(a, "-") {
			n++
		}
	}
	if n < min {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}
