// Package toolchain is the Go installation that laplace drives.
package toolchain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
)

// Toolchain is the Go installation of the go command on PATH, honoring
// GOTOOLCHAIN.
type Toolchain struct {
	goVersion string
	goroot    string
}

// New locates the Go installation.
func New() (*Toolchain, error) {
	out, err := exec.Command("go", "env", "-json", "GOROOT", "GOVERSION").Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("go env: %w\n%s", err, bytes.TrimSpace(exitErr.Stderr))
		}
		return nil, fmt.Errorf("go env: %w", err)
	}
	var env struct{ GOROOT, GOVERSION string }
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	return &Toolchain{goVersion: env.GOVERSION, goroot: env.GOROOT}, nil
}

// GoVersion returns the Go version, such as "go1.27.1".
func (t *Toolchain) GoVersion() string { return t.goVersion }
