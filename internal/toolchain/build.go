package toolchain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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

	overlayPath, err := overlayStdPkg(t.goroot, t.cacheDir)
	if err != nil {
		return nil, fmt.Errorf("overlay: %w", err)
	}

	cmd := t.wasip1GoCmd("test", "-c", "-overlay", overlayPath, "-o", wasmPath, importPath)
	if _, err := runCmd(cmd); err != nil {
		var cmdErr *cmdError
		if !errors.As(err, &cmdErr) {
			// The build was never attempted, for example because the go
			// command could not start.
			return nil, fmt.Errorf("go test -c %s: %w", importPath, err)
		}
		msg := string(bytes.TrimSpace(cmdErr.stderr))
		if bytes.Contains(cmdErr.stdout, []byte("[setup failed]")) {
			// When loading the package fails, the go command prints
			// "FAIL\t<package> [setup failed]" to stdout, as go test does.
			return nil, ErrSetupFailed.With(msg)
		}
		return nil, ErrBuildFailed.With(msg)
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

// buildCompiler builds cmd/compile with the changes under overlay/compiler and
// returns the path of the executable, which is put under cacheDir. The compiler
// is reused if it already exists in cacheDir.
func buildCompiler(goroot, cacheDir string) (compilerPath string, err error) {
	overlayPath, err := overlayCompiler(goroot, cacheDir)
	if err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	// The path of the overlay.json depends on the changes and GOROOT, so either
	// changing gives another compiler.
	h := sha256.Sum256([]byte(overlayPath))
	compilerPath = filepath.Join(cacheDir, "compiler-"+hex.EncodeToString(h[:8]), "compile")
	if _, err := os.Stat(compilerPath); err == nil {
		return compilerPath, nil
	}
	if err := os.MkdirAll(filepath.Dir(compilerPath), 0o755); err != nil {
		return "", err
	}
	// Build into a temporary file and rename it into place, so that laplace
	// processes running at the same time never see a half-written compiler.
	f, err := os.CreateTemp(filepath.Dir(compilerPath), "compile.tmp-")
	if err != nil {
		return "", err
	}
	f.Close()
	defer os.Remove(f.Name())
	cmd := exec.Command(filepath.Join(goroot, "bin", "go"), "build", "-overlay", overlayPath, "-o", f.Name(), "cmd/compile")
	// Run outside any module, so that the go.mod or go.work of the user's module
	// does not get in the way.
	cmd.Dir = cacheDir
	cmd.Env = append(cmd.Environ(), "GOTOOLCHAIN=local", "GOROOT="+goroot)
	if _, err := runCmd(cmd); err != nil {
		return "", fmt.Errorf("go build cmd/compile: %w", err)
	}
	return compilerPath, os.Rename(f.Name(), compilerPath)
}
