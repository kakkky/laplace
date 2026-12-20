// Package command implements the laplace command line.
package command

import (
	"errors"
	"fmt"
	"io"
	"runtime/debug"

	"github.com/kakkky/laplace/internal/toolchain"
)

const (
	exitSuccess      = 0
	exitFailure      = 1
	exitInvalidUsage = 2
)

// Run runs the laplace command with args (without the program name) and
// returns the exit code. Errors are reported to stderr.
func Run(args []string, stdout, stderr io.Writer) (exitCode int) {
	err := run(args, stdout)
	switch {
	case err == nil:
		return exitSuccess
	case errors.Is(err, ErrTestsFailed):
		return exitFailure
	case errors.Is(err, ErrInvalidUsage):
		fmt.Fprintf(stderr, "laplace: %v\n", err)
		return exitInvalidUsage
	default:
		fmt.Fprintf(stderr, "laplace: %v\n", err)
		return exitFailure
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return ErrInvalidUsage.With("no command given\n\n" + usage)
	}
	switch args[0] {
	case "test":
		return runTest(args[1:], ".", stdout)
	case "version":
		return runVersion(stdout)
	case "help", "-h", "-help", "--help":
		return runHelp(stdout, args[1:])
	}
	return ErrInvalidUsage.With(fmt.Sprintf("unknown command %q\n\n%s", args[0], usage))
}

func runVersion(w io.Writer) error {
	laplaceVersion := "(devel)"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		laplaceVersion = bi.Main.Version
	}
	fmt.Fprintf(w, "laplace %s\n", laplaceVersion)

	tc, err := toolchain.New(".")
	if err != nil {
		return err
	}
	goVersion := tc.GoVersion()
	if toolchain.IsSupportedGoVersion(goVersion) {
		fmt.Fprintf(w, "go: %s (supported)\n", goVersion)
	} else {
		fmt.Fprintf(w, "go: %s (not supported; supported: %s)\n", goVersion, toolchain.SupportedGoVersions())
	}
	return nil
}

func runHelp(w io.Writer, args []string) error {
	var topic string
	if len(args) > 0 {
		topic = args[0]
	}
	switch topic {
	case "test":
		fmt.Fprintln(w, testUsage)
	default:
		fmt.Fprintln(w, usage)
	}
	return nil
}
