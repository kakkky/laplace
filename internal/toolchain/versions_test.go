package toolchain

import (
	"strings"
	"testing"
)

func TestSupported(t *testing.T) {
	for _, v := range []string{"go1.25.0", "go1.26.12", "go1.27.1", "go1.27"} {
		if !supported(v) {
			t.Errorf("supported(%q) = false", v)
		}
	}
	for _, v := range []string{"go1.24.9", "go1.28.0", "go1.250", "devel go1.28-abc"} {
		if supported(v) {
			t.Errorf("supported(%q) = true", v)
		}
	}
	tc := &Toolchain{GOVERSION: "go1.24.9"}
	if err := tc.CheckSupported(); err == nil || !strings.Contains(err.Error(), "go1.25") {
		t.Errorf("CheckSupported for go1.24.9 = %v", err)
	}
}
