package toolchain

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/kakkky/laplace/internal/pkg/errs"
)

var (
	// ErrSetupFailed reports that building the tests failed while loading
	// the package, before compiling. go test reports [setup failed] then,
	// not [build failed].
	ErrSetupFailed = errs.New("setup failed")
	// ErrBuildFailed reports that compiling the tests failed.
	ErrBuildFailed = errs.New("build failed")
)

// BuildPackageTest builds the tests of the package for wasip1 and returns the
// wasm module.
func (t *Toolchain) BuildPackageTest(importPath string) (wasm []byte, err error) {
	// go test -c only writes to a file, so build into a temporary directory
	// and read it back.
	tmpDir, err := os.MkdirTemp("", "laplace-build-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	wasmPath := filepath.Join(tmpDir, "test.wasm")

	overlayDir := t.cacheDir
	if overlayDir == "" {
		overlayDir = tmpDir
	}
	overlayPath, err := overlayStdPkg(t.goroot, overlayDir)
	if err != nil {
		return nil, fmt.Errorf("overlay: %w", err)
	}

	cmd := t.wasip1GoCmd("test", "-c", "-overlay", overlayPath, "-o", wasmPath, importPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		// Whether the go command ran and exited with a non-zero code.
		exited := errors.As(err, new(*exec.ExitError))
		msg := string(bytes.TrimSpace(stderr.Bytes()))
		switch {
		case exited && bytes.Contains(stdout.Bytes(), []byte("[setup failed]")):
			// When loading the package fails, the go command prints
			// "FAIL\t<package> [setup failed]" to stdout, as go test does.
			return nil, ErrSetupFailed.With(msg)
		case exited:
			return nil, ErrBuildFailed.With(msg)
		default:
			// The build was never attempted, for example because the go
			// command could not start.
			return nil, fmt.Errorf("go test -c %s: %w", importPath, err)
		}
	}
	wasm, err = os.ReadFile(wasmPath)
	switch {
	case err == nil:
		return wasm, nil
	case errors.Is(err, fs.ErrNotExist):
		// go test -c succeeds without writing anything if the package has no
		// _test.go files left when built for wasip1. Like "[no test files]"
		// in go test, this is not a failure, so return nil.
		return nil, nil
	default:
		return nil, err
	}
}
