package command

import (
	"fmt"
	"io"
	"runtime/debug"

	"github.com/kakkky/laplace/internal/toolchain"
)

func runVersion(w io.Writer) int {
	v := "(devel)"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		v = bi.Main.Version
	}
	fmt.Fprintf(w, "laplace %s\n", v)
	if tc, err := toolchain.New(); err == nil {
		status := "supported"
		if tc.CheckSupported() != nil {
			status = "not supported"
		}
		fmt.Fprintf(w, "go: %s (%s)\n", tc.GOVERSION, status)
	}
	fmt.Fprintf(w, "supported Go versions: %s\n", toolchain.SupportedVersions())
	return 0
}
