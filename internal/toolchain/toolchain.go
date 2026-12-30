// Orchestrator: the flow of inspecting the Go installation, preparing the overlay and the patched
// compiler, and listing packages and building tests with the go command.

// Package toolchain is the Go installation that laplace drives.
package toolchain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kakkky/laplace/internal/pkg/errs"
)

// --- Toolchain ---

// Toolchain is the Go installation of the go command on PATH, honoring
// GOTOOLCHAIN.
type Toolchain struct {
	// goVersion is the Go version of the go command, such as "go1.27.1".
	goVersion string
	// stdPkgOverlayPath is the overlay.json that changes the standard library
	// for the guest, in the GOROOT of cmd.
	stdPkgOverlayPath string

	// versions decides whether laplace supports a Go version.
	versions *goVersionManager
	// cmd runs go commands with the GOROOT that New makes, whose tools are
	// swapped for the patched ones (goPatcher).
	cmd *goCommander
	// goList reads the output of go list.
	goList *goListParser
}

// New locates the Go installation whose go command runs in workDir.
func New(workDir string) (*Toolchain, error) {
	workDir, err := filepath.Abs(workDir)
	if err != nil {
		return nil, err
	}
	out, err := newGoCommander(goCommanderConfig{workDir: workDir}).run(targetHost, "env", "-json", "GOROOT", "GOVERSION", "GOTOOLDIR")
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	var env struct{ GOROOT, GOVERSION, GOTOOLDIR string }
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	// Without a user cache directory (as without $HOME), keep the cache in the
	// temporary directory and reuse it from there.
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	cacheDir := filepath.Join(base, "laplace")
	patcher := newGoPatcher(env.GOROOT, env.GOTOOLDIR, cacheDir, newGofileChangeApplier())
	patched, err := patcher.patch()
	if err != nil {
		return nil, fmt.Errorf("patching Go: %w", err)
	}
	cmd := newGoCommander(goCommanderConfig{
		goroot:  patched.gorootPath,
		goCache: patched.goCachePath,
		workDir: workDir,
	})
	return &Toolchain{
		goVersion:         env.GOVERSION,
		stdPkgOverlayPath: patched.stdPkgOverlayPath,
		versions:          newGoVersionManager(),
		cmd:               cmd,
		goList:            newGoListParser(),
	}, nil
}

// GoVersion returns the Go version, such as "go1.27.1".
func (t *Toolchain) GoVersion() string { return t.goVersion }

// CheckGoVersion returns an ErrUnsupportedGoVersion error if laplace does not
// support the Go version of t. Its message lists the supported versions and
// how to select one with GOTOOLCHAIN.
func (t *Toolchain) CheckGoVersion() error { return t.versions.check(t.goVersion) }

// --- Listing packages ---

// Package is a package that go list reports.
type Package struct {
	ImportPath string
	Dir        string // the package directory; empty if the package was not found
}

// ListPackages lists the packages that match patterns, as built for wasip1.
// Packages that cannot be loaded are listed too (-e); the go command reports
// why when they are built.
func (t *Toolchain) ListPackages(patterns []string) ([]Package, error) {
	out, err := t.cmd.run(targetGuest, append([]string{"list", "-e", "-json=ImportPath,Dir"}, patterns...)...)
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	var pkgs []Package
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p Package
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// --- Dependencies that do not build for wasip1 ---

// Wasip1IncompatiblePackage is a package with files that are built for the
// host but left out when building for wasip1. Tests that depend on such a
// package cannot run on wasip1.
type Wasip1IncompatiblePackage struct {
	ImportPath string
	CgoFiles   []string // files that use cgo, which wasip1 lacks
	OtherFiles []string // files left out by build constraints (//go:build, _linux.go, ...)
}

// Wasip1IncompatiblePackages returns the Wasip1IncompatiblePackages outside
// the standard library among the dependencies of the tests of importPath,
// including the tests themselves.
func (t *Toolchain) Wasip1IncompatiblePackages(importPath string) ([]Wasip1IncompatiblePackage, error) {
	host, err := t.listDeps(targetHost, importPath)
	if err != nil {
		return nil, err
	}
	wasip1, err := t.listDeps(targetGuest, importPath)
	if err != nil {
		return nil, err
	}
	// Index the files built for wasip1 by import path.
	wasip1Files := map[string][]string{}
	for _, p := range wasip1 {
		wasip1Files[p.ImportPath] = p.GoFiles
	}
	var incompatibles []Wasip1IncompatiblePackage
	for _, h := range host {
		built := wasip1Files[h.ImportPath]
		b := Wasip1IncompatiblePackage{ImportPath: h.ImportPath}
		for _, f := range h.CgoFiles {
			if !slices.Contains(built, f) {
				b.CgoFiles = append(b.CgoFiles, f)
			}
		}
		for _, f := range h.GoFiles {
			if !slices.Contains(built, f) {
				b.OtherFiles = append(b.OtherFiles, f)
			}
		}
		if len(b.CgoFiles) > 0 || len(b.OtherFiles) > 0 {
			incompatibles = append(incompatibles, b)
		}
	}
	return incompatibles, nil
}

// --- Building tests ---

var (
	// ErrUnsupportedGoVersion reports that laplace does not support the Go
	// version of the go command.
	ErrUnsupportedGoVersion = errs.New("unsupported Go version")
	// ErrSetupFailed reports that building the tests failed while loading
	// the package, before compiling. go test reports [setup failed] then,
	// not [build failed].
	ErrSetupFailed = errs.New("setup failed")
	// ErrBuildFailed reports that compiling the tests failed.
	ErrBuildFailed = errs.New("build failed")
)

// Preempt is how finely goroutines may be preempted (-preempt).
type Preempt int

const (
	// PreemptSync switches goroutines only at synchronization points (channels, mutexes, Gosched and so on).
	PreemptSync Preempt = iota
	// PreemptCall also preempts at entries to functions outside the standard library.
	PreemptCall
)

// BuildOptions configures building tests. The zero value builds with PreemptSync.
type BuildOptions struct {
	Preempt Preempt
}

// BuildPackageTest builds the tests of the package for wasip1 as opts says and
// returns the wasm module.
func (t *Toolchain) BuildPackageTest(importPath string, opts BuildOptions) (wasm []byte, err error) {
	// go test -c only writes to a file, so build into a temporary directory
	// and read it back.
	tmpDir, err := os.MkdirTemp("", "laplace-build-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	wasmPath := filepath.Join(tmpDir, "test.wasm")

	args := []string{"test", "-c", "-overlay", t.stdPkgOverlayPath, "-o", wasmPath}
	gcflags, err := t.gcflags(importPath, opts)
	if err != nil {
		return nil, err
	}
	args = append(args, gcflags...)
	stdout, err := t.cmd.run(targetGuest, append(args, importPath)...)
	if err != nil {
		if !errors.Is(err, errCmdFailed) {
			// The build was never attempted, for example because the go
			// command could not start.
			return nil, fmt.Errorf("go test -c %s: %w", importPath, err)
		}
		msg := err.Error()
		if bytes.Contains(stdout, []byte("[setup failed]")) {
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

// gcflags returns the -gcflags that, as opts says, add compiler flags to each
// package outside the standard library that the tests of importPath depend on,
// or nil if there are none to add. What laplace explores is the order the
// user's code runs in, so the standard library (runtime included) is left as
// it is. No package pattern means "outside the standard library" as all means
// everything, so the packages are named one by one.
func (t *Toolchain) gcflags(importPath string, opts BuildOptions) ([]string, error) {
	var compileFlags []string
	switch opts.Preempt {
	case PreemptSync:
	case PreemptCall:
		// Call runtime.laplaceMayMoreStackPreempt at every function entry. -l
		// disables inlining, which would remove the entries to small functions
		// such as accessors and leave no place to preempt between them.
		compileFlags = []string{"-l", "-d=maymorestack=runtime.laplaceMayMoreStackPreempt"}
	}
	if len(compileFlags) == 0 {
		return nil, nil
	}
	deps, err := t.listDeps(targetGuest, importPath)
	if err != nil {
		return nil, err
	}
	var gcflags []string
	for _, p := range deps {
		gcflags = append(gcflags, "-gcflags="+p.ImportPath+"="+strings.Join(compileFlags, " "))
	}
	return gcflags, nil
}

// listDeps returns the dependencies of the tests of importPath as built for
// target, outside the standard library.
func (t *Toolchain) listDeps(target buildTarget, importPath string) ([]depPackage, error) {
	goListOutput, err := t.cmd.run(target, "list", "-e", "-deps", "-test", "-json=ImportPath,Standard,GoFiles,CgoFiles", importPath)
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	deps, err := t.goList.parseDeps(goListOutput)
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	return deps, nil
}
