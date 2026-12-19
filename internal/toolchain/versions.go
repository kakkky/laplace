package toolchain

import (
	"strings"
)

// supportedVersions lists the Go minor versions whose sources the patches are
// known to apply to.
var supportedVersions = []string{"go1.25", "go1.26", "go1.27"}

// SupportedVersions lists the supported Go versions for display.
func SupportedVersions() string { return strings.Join(supportedVersions, ", ") }

func supported(goversion string) bool {
	for _, v := range supportedVersions {
		if goversion == v || strings.HasPrefix(goversion, v+".") {
			return true
		}
	}
	return false
}
