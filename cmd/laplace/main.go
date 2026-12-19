// Command laplace runs Go tests under deterministic simulation.
//
// Usage:
//
//	laplace version
package main

import (
	"os"

	"github.com/kakkky/laplace/internal/command"
)

func main() {
	exitCode := command.Run(os.Args[1:], os.Stdout, os.Stderr)
	os.Exit(exitCode)
}
