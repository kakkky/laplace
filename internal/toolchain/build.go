package toolchain

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

	cmd := t.wasip1GoCmd("test", "-c", "-o", wasmPath, importPath)
	if _, err := cmdOutput(cmd); err != nil {
		return nil, fmt.Errorf("go test -c %s: %w", importPath, err)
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
