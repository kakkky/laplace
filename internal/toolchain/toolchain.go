// Package toolchain is the Go installation that laplace drives.
package toolchain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kakkky/laplace/internal/pkg/errs"
)

// --- Toolchain ---

// Toolchain is the Go installation of the go command on PATH, honoring
// GOTOOLCHAIN.
type Toolchain struct {
	goVersion string
	// goroot is the GOROOT of go commands: New makes it a GOROOT whose compiler is
	// swapped for the patched one (swapGoroot).
	goroot string
	// goCache is the GOCACHE for goroot only.
	goCache string
	// workDir is the working directory of go commands; package patterns and
	// go.mod are resolved relative to it.
	workDir string
	// cacheDir is where overlays and the patched compiler are kept.
	cacheDir string
}

// New locates the Go installation whose go command runs in workDir.
func New(workDir string) (*Toolchain, error) {
	workDir, err := filepath.Abs(workDir)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("go", "env", "-json", "GOROOT", "GOVERSION", "GOTOOLDIR")
	cmd.Dir = workDir
	out, err := runCmd(cmd)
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
	compilerPath, err := buildCompiler(env.GOROOT, cacheDir)
	if err != nil {
		return nil, fmt.Errorf("compiler: %w", err)
	}
	goroot, err := swapGoroot(env.GOROOT, env.GOTOOLDIR, compilerPath, cacheDir)
	if err != nil {
		return nil, fmt.Errorf("compiler: %w", err)
	}
	return &Toolchain{
		goVersion: env.GOVERSION,
		goroot:    goroot,
		// The patched compiler reports the same version as the original one, so
		// the go command cannot tell their results apart in the build cache.
		// Without a cache of its own, the results of the original compiler
		// would be used as they are.
		goCache:  goroot + "-gocache",
		workDir:  workDir,
		cacheDir: cacheDir,
	}, nil
}

// GoVersion returns the Go version, such as "go1.27.1".
func (t *Toolchain) GoVersion() string { return t.goVersion }

// --- The patched compiler that New makes ---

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

// overlayCompiler applies the changes to the compiler under overlay/compiler to
// goroot/src, puts the result under dir in the form go build -overlay takes,
// and returns the path of the overlay.json.
func overlayCompiler(goroot, dir string) (string, error) {
	files, err := patchedFiles(goroot, "overlay/compiler")
	if err != nil {
		return "", err
	}
	return writeOverlay(goroot, files, dir)
}

// swapGoroot makes under cacheDir a GOROOT to use in place of goroot, and
// returns its path. It is made of symlinks to goroot, except that the compile
// in GOTOOLDIR points to compilerPath. The go command offers no way to choose the
// compiler and always runs the compile in GOTOOLDIR, so the whole GOROOT is
// swapped. The installation itself is never written to. The GOROOT is reused if
// it already exists in cacheDir.
func swapGoroot(goroot, goToolDir, compilerPath, cacheDir string) (string, error) {
	// Name the GOROOT by compilerPath, and reuse it if it exists: another compiler
	// gives another GOROOT.
	h := sha256.Sum256([]byte(compilerPath))
	name := "goroot-" + hex.EncodeToString(h[:8])
	swapped := filepath.Join(cacheDir, name)
	if _, err := os.Stat(swapped); err == nil {
		return swapped, nil
	}
	// Build in a temporary directory and rename it into place, so that laplace
	// processes running at the same time never see a half-built GOROOT.
	tmpDir, err := os.MkdirTemp(cacheDir, name+".tmp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	// GOTOOLDIR is goroot/pkg/tool/<GOHOSTOS>_<GOHOSTARCH>. The directories on the
	// way to compile (pkg, pkg/tool and pkg/tool/<GOHOSTOS>_<GOHOSTARCH>) are made,
	// and everything else is a symlink to goroot: the contents of a directory
	// linked as a whole are those of goroot, so a directory holding compile cannot
	// be one.
	pkgDir := filepath.Join(goroot, "pkg")                              // goroot/pkg
	pkgToolDir := filepath.Join(pkgDir, "tool")                         // goroot/pkg/tool
	goToolDirName := filepath.Base(goToolDir)                           // <GOHOSTOS>_<GOHOSTARCH>, such as darwin_arm64
	swappedPkgDir := filepath.Join(tmpDir, "pkg")                       // swapped/pkg
	swappedPkgToolDir := filepath.Join(swappedPkgDir, "tool")           // swapped/pkg/tool
	swappedGoToolDir := filepath.Join(swappedPkgToolDir, goToolDirName) // swapped/pkg/tool/<GOHOSTOS>_<GOHOSTARCH>
	swappedCompile := filepath.Join(swappedGoToolDir, "compile")        // swapped/pkg/tool/<GOHOSTOS>_<GOHOSTARCH>/compile

	// In the GOROOT: link all but pkg, and make pkg.
	if err := linkEntries(goroot, tmpDir, "pkg"); err != nil {
		return "", err
	}
	if err := os.Mkdir(swappedPkgDir, 0o755); err != nil {
		return "", err
	}

	// In pkg: link all but tool, and make tool.
	if err := linkEntries(pkgDir, swappedPkgDir, "tool"); err != nil {
		return "", err
	}
	if err := os.Mkdir(swappedPkgToolDir, 0o755); err != nil {
		return "", err
	}

	// In pkg/tool: link all but <GOHOSTOS>_<GOHOSTARCH>, and make it.
	if err := linkEntries(pkgToolDir, swappedPkgToolDir, goToolDirName); err != nil {
		return "", err
	}
	if err := os.Mkdir(swappedGoToolDir, 0o755); err != nil {
		return "", err
	}

	// In GOTOOLDIR: link all but compile, and point compile to compilerPath.
	if err := linkEntries(goToolDir, swappedGoToolDir, "compile"); err != nil {
		return "", err
	}
	if err := os.Symlink(compilerPath, swappedCompile); err != nil {
		return "", err
	}

	// Rename the GOROOT into place. If another laplace process made it first, the
	// rename fails, but that GOROOT is the same and is used.
	if err := os.Rename(tmpDir, swapped); err != nil {
		if _, statErr := os.Stat(swapped); statErr != nil {
			return "", err
		}
	}
	return swapped, nil
}

// linkEntries makes in dst a symlink to each entry of src, except the one named
// skip.
func linkEntries(src, dst, skip string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == skip {
			continue
		}
		if err := os.Symlink(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// --- Supported Go versions ---

// supportedGoVersions lists the Go minor versions laplace is known to work with.
var supportedGoVersions = []string{"go1.27"}

// SupportedGoVersions lists the supported Go versions for display.
func SupportedGoVersions() string { return strings.Join(supportedGoVersions, ", ") }

// LatestSupportedGoVersion returns the latest supported Go minor version.
func LatestSupportedGoVersion() string { return supportedGoVersions[len(supportedGoVersions)-1] }

// IsSupportedGoVersion reports whether laplace supports goversion.
func IsSupportedGoVersion(goversion string) bool {
	for _, v := range supportedGoVersions {
		if goversion == v || strings.HasPrefix(goversion, v+".") {
			return true
		}
	}
	return false
}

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
	cmd := t.wasip1GoCmd(append([]string{"list", "-e", "-json=ImportPath,Dir"}, patterns...)...)
	out, err := runCmd(cmd)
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
	host, err := listDepPackages(t.goCmd, importPath)
	if err != nil {
		return nil, err
	}
	wasip1, err := listDepPackages(t.wasip1GoCmd, importPath)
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

	overlayPath, err := overlayStdPkg(t.goroot, t.cacheDir)
	if err != nil {
		return nil, fmt.Errorf("overlay: %w", err)
	}

	args := []string{"test", "-c", "-overlay", overlayPath, "-o", wasmPath}
	gcflags, err := t.gcflags(importPath, opts)
	if err != nil {
		return nil, err
	}
	args = append(args, gcflags...)
	cmd := t.wasip1GoCmd(append(args, importPath)...)
	stdout, err := runCmd(cmd)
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
	deps, err := listDepPackages(t.wasip1GoCmd, importPath)
	if err != nil {
		return nil, err
	}
	var gcflags []string
	for _, p := range deps {
		gcflags = append(gcflags, "-gcflags="+p.ImportPath+"="+strings.Join(compileFlags, " "))
	}
	return gcflags, nil
}

// overlayStdPkg applies the changes to the standard library under
// overlay/stdpkg to goroot/src, puts the result under dir in the form go build
// -overlay takes, and returns the path of the overlay.json.
func overlayStdPkg(goroot, dir string) (string, error) {
	files, err := patchedFiles(goroot, "overlay/stdpkg")
	if err != nil {
		return "", err
	}
	return writeOverlay(goroot, files, dir)
}
