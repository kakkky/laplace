// Package toolchain is the Go installation that laplace drives.
package toolchain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Toolchain is the Go installation of the go command on PATH, honoring
// GOTOOLCHAIN.
type Toolchain struct {
	goVersion string
	goroot    string
	// workDir is the working directory of go commands; package patterns and
	// go.mod are resolved relative to it.
	workDir string
	// cacheDir is where overlays are kept. It is empty if there is no user
	// cache directory, and then each build writes its overlay to a temporary
	// directory.
	cacheDir string
}

// New locates the Go installation whose go command runs in workDir.
func New(workDir string) (*Toolchain, error) {
	workDir, err := filepath.Abs(workDir)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("go", "env", "-json", "GOROOT", "GOVERSION")
	cmd.Dir = workDir
	out, err := cmdOutput(cmd)
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	var env struct{ GOROOT, GOVERSION string }
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	var cacheDir string
	if base, err := os.UserCacheDir(); err == nil {
		cacheDir = filepath.Join(base, "laplace")
	}
	return &Toolchain{
		goVersion: env.GOVERSION,
		goroot:    env.GOROOT,
		workDir:   workDir,
		cacheDir:  cacheDir,
	}, nil
}

// GoVersion returns the Go version, such as "go1.27.1".
func (t *Toolchain) GoVersion() string { return t.goVersion }

// goCmd returns the go command of this installation.
func (t *Toolchain) goCmd(args ...string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(t.goroot, "bin", "go"), args...)
	cmd.Dir = t.workDir
	// Without GOTOOLCHAIN=local, the go command could switch to another Go
	// version following the go.mod in workDir, and differ from what New found.
	cmd.Env = append(cmd.Environ(), "GOTOOLCHAIN=local")
	return cmd
}

// wasip1GoCmd returns the go command of this installation targeting wasip1.
func (t *Toolchain) wasip1GoCmd(args ...string) *exec.Cmd {
	cmd := t.goCmd(args...)
	cmd.Env = append(cmd.Env, "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	return cmd
}

// cmdOutput runs cmd and returns its stdout. On failure, the error includes
// its stderr.
func cmdOutput(cmd *exec.Cmd) ([]byte, error) {
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("%w\n%s", err, bytes.TrimSpace(exitErr.Stderr))
		}
		return nil, err
	}
	return out, nil
}
