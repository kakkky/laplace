// Command laplace runs Go tests under deterministic simulation.
//
// Usage:
//
//	laplace test [packages] [flags]
//	laplace version
//
// Run "laplace help test" for the flags.
package main

import (
	"os"

	"github.com/kakkky/laplace/internal/command"
)

func main() {
	os.Exit(command.Run(os.Args[1:], os.Stdout, os.Stderr))
}
