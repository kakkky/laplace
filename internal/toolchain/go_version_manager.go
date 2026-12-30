// Logic: manages the Go versions laplace supports, and decides whether the version of the local Go
// is supported.

package toolchain

import (
	"fmt"
	"strings"
)

// supportedGoVersions are the minor versions of Go that laplace has been checked to work with,
// oldest first.
var supportedGoVersions = []string{"go1.27"}

// goVersionManager manages the Go versions laplace supports.
type goVersionManager struct {
	// supported are the supported minor versions of Go, oldest first.
	supported []string
}

func newGoVersionManager() *goVersionManager {
	return &goVersionManager{supported: supportedGoVersions}
}

// check returns an ErrUnsupportedGoVersion, describing the supported versions and how to select
// one with GOTOOLCHAIN, if laplace does not support version as reported by go env GOVERSION.
// Supported are the supported minor versions themselves and their patch releases.
func (m *goVersionManager) check(version string) error {
	for _, s := range m.supported {
		if version == s || strings.HasPrefix(version, s+".") {
			return nil
		}
	}
	return ErrUnsupportedGoVersion.With(fmt.Sprintf("%s is not supported (supported: %s); select a supported Go with GOTOOLCHAIN, e.g. GOTOOLCHAIN=%s",
		version, strings.Join(m.supported, ", "), m.supported[len(m.supported)-1]))
}
