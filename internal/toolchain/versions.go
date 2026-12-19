package toolchain

import "strings"

// supportedGoVersions lists the Go minor versions laplace is known to work with.
var supportedGoVersions = []string{"go1.27"}

// SupportedGoVersions lists the supported Go versions for display.
func SupportedGoVersions() string { return strings.Join(supportedGoVersions, ", ") }

// IsSupportedGoVersion reports whether laplace supports goversion.
func IsSupportedGoVersion(goversion string) bool {
	for _, v := range supportedGoVersions {
		if goversion == v || strings.HasPrefix(goversion, v+".") {
			return true
		}
	}
	return false
}
