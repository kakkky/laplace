// Package command implements the laplace command line: it routes
// subcommands and turns flags into calls to build and simulator.
package command

import (
	"fmt"
	"io"
)

// Run runs the laplace command with args (without the program name) and
// returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "test":
		return runTest(args[1:], stdout, stderr)
	case "version":
		return runVersion(stdout)
	case "help", "-h", "-help", "--help":
		if len(args) > 1 && args[1] == "test" {
			fmt.Fprint(stdout, testUsage)
		} else {
			fmt.Fprint(stdout, usage)
		}
		return 0
	}
	fmt.Fprintf(stderr, "laplace: unknown command %q\n\n%s", args[0], usage)
	return 2
}

const usage = `laplace runs Go tests under deterministic simulation.

Usage:

	laplace test [packages] [flags]   explore seeds, or replay one with -seed
	laplace version                   print the version and supported Go versions

Run "laplace help test" for the flags.
`
