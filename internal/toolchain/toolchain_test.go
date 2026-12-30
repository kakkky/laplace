package toolchain

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/pkg/testhelper"
)

// --- Toolchain ---

func TestNew(t *testing.T) {
	for _, tt := range []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{
			name: "go on PATH: a toolchain with its Go version",
		},
		{
			name:    "a bogus GOTOOLCHAIN: the error of go",
			env:     map[string]string{"GOTOOLCHAIN": "bogus"},
			wantErr: `invalid GOTOOLCHAIN "bogus"`,
		},
		{
			name:    "no go on PATH: an error",
			env:     map[string]string{"PATH": ""},
			wantErr: "executable file not found",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			tc, err := New(t.TempDir(), testhelper.CacheDir(t))
			if tt.wantErr == "" {
				require.NoError(t, err)
				assert.True(t, strings.HasPrefix(tc.GoVersion(), "go"), "GoVersion() = %q", tc.GoVersion())
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// --- Listing packages ---

func TestToolchain_ListPackages(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"a/a.go": {"package a"},
		"b/b.go": {"package b"},
	})
	tc, err := New(workDir, testhelper.CacheDir(t))
	require.NoError(t, err)
	pkgA := Package{ImportPath: "m/a", Dir: filepath.Join(workDir, "a")}
	pkgB := Package{ImportPath: "m/b", Dir: filepath.Join(workDir, "b")}

	for _, tt := range []struct {
		name     string
		patterns []string
		want     []Package
	}{
		{
			name:     "./...: all the packages",
			patterns: []string{"./..."},
			want:     []Package{pkgA, pkgB},
		},
		{
			name:     "a directory: its package",
			patterns: []string{"./a"},
			want:     []Package{pkgA},
		},
		{
			name:     "two directories: both packages",
			patterns: []string{"./a", "./b"},
			want:     []Package{pkgA, pkgB},
		},
		{
			name:     "an import path pattern: the packages it matches",
			patterns: []string{"m/..."},
			want:     []Package{pkgA, pkgB},
		},
		{
			name:     "a missing directory: a package without a directory",
			patterns: []string{"./nothing"},
			want:     []Package{{ImportPath: "./nothing"}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pkgs, err := tc.ListPackages(tt.patterns)
			require.NoError(t, err)
			assert.Equal(t, tt.want, pkgs)
		})
	}
}

// --- Dependencies that do not build for wasip1 ---

func TestToolchain_Wasip1IncompatiblePackages(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"cg/cg.go": {
			`package cg`,
			`// #include <stdlib.h>`,
			`import "C"`,
			`func Abs(x int) int { return int(C.abs(C.int(x))) }`,
		},
		"cg/cg_test.go": {
			`package cg`,
			`import "testing"`,
			`func TestAbs(t *testing.T) { Abs(-1) }`,
		},
		"native/native.go": {
			`//go:build !wasip1`,
			`package native`,
			`func F() {}`,
		},
		"usesnative/usesnative_test.go": {
			`package usesnative`,
			`import (`,
			`	"testing"`,
			`	"m/native"`,
			`)`,
			`func TestF(t *testing.T) { native.F() }`,
		},
		"plain/plain_test.go": {
			`package plain`,
			`import "testing"`,
			`func TestP(t *testing.T) {}`,
		},
	})
	tc, err := New(workDir, testhelper.CacheDir(t))
	require.NoError(t, err)

	for _, tt := range []struct {
		name       string
		importPath string
		want       []Wasip1IncompatiblePackage
	}{
		{
			name:       "a package with cgo: its cgo files",
			importPath: "m/cg",
			want:       []Wasip1IncompatiblePackage{{ImportPath: "m/cg", CgoFiles: []string{"cg.go"}}},
		},
		{
			name:       "a dependency left out by a build constraint: its files",
			importPath: "m/usesnative",
			want:       []Wasip1IncompatiblePackage{{ImportPath: "m/native", OtherFiles: []string{"native.go"}}},
		},
		{
			name:       "a plain package: none",
			importPath: "m/plain",
			want:       nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			incompatibles, err := tc.Wasip1IncompatiblePackages(tt.importPath)
			require.NoError(t, err)
			assert.Equal(t, tt.want, incompatibles)
		})
	}
}

// --- Building tests ---

func TestToolchain_BuildPackageTest(t *testing.T) {
	for _, tt := range []struct {
		name     string
		files    map[string][]string
		opts     BuildOptions
		wantErr  error
		wantWasm bool
		// wantPreemptHook is whether the hook at function entries
		// (laplaceMayMoreStackPreempt) calls sched_next_preempt_call of the host.
		wantPreemptHook bool
	}{
		{
			name: "tests: a wasm with the overlay",
			files: map[string][]string{
				"a_test.go": {
					`package m`,
					`import "testing"`,
					`func TestA(t *testing.T) {}`,
				},
			},
			wantWasm: true,
		},
		{
			name: "PreemptCall: a wasm that calls the host at function entries",
			files: map[string][]string{
				"a_test.go": {
					`package m`,
					`import "testing"`,
					`func TestA(t *testing.T) {}`,
				},
			},
			opts:            BuildOptions{Preempt: PreemptCall},
			wantWasm:        true,
			wantPreemptHook: true,
		},
		{
			name: "cgo: build failed",
			files: map[string][]string{
				"cgo.go": {
					`package m`,
					`// #include <stdlib.h>`,
					`import "C"`,
					`func Abs(x int) int { return int(C.abs(C.int(x))) }`,
				},
				"cgo_test.go": {
					`package m`,
					`import "testing"`,
					`func TestAbs(t *testing.T) { Abs(-1) }`,
				},
			},
			wantErr: ErrBuildFailed,
		},
		{
			name: "a type error: build failed",
			files: map[string][]string{
				"a_test.go": {
					`package m`,
					`import "testing"`,
					`func TestA(t *testing.T) { undefinedThing() }`,
				},
			},
			wantErr: ErrBuildFailed,
		},
		{
			name: "a syntax error: setup failed",
			files: map[string][]string{
				"a_test.go": {
					`package m`,
					`func {`,
				},
			},
			wantErr: ErrSetupFailed,
		},
		{
			name: "no test files: no wasm",
			files: map[string][]string{
				"a.go": {`package m`},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			workDir := testhelper.SetupTempModule(t, "m", tt.files)
			tc, err := New(workDir, testhelper.CacheDir(t))
			require.NoError(t, err)

			wasm, err := tc.BuildPackageTest("m", tt.opts)
			require.ErrorIs(t, err, tt.wantErr)
			if tt.wantWasm {
				assert.True(t, bytes.HasPrefix(wasm, []byte("\x00asm")), "not a wasm module")
				// The runtime under overlay/stdpkg imports laplace.sched_next_goroutine, so the
				// import shows that the overlay applied. A wasm import is a module
				// name and a function name, each prefixed with its length.
				assert.True(t, bytes.Contains(wasm, []byte("\x07laplace\x14sched_next_goroutine")), "no import of laplace.sched_next_goroutine")
				// laplaceMayMoreStackPreempt is linked, and so its import is in the
				// module, only when -gcflags makes function entries call it.
				assert.Equal(t, tt.wantPreemptHook, bytes.Contains(wasm, []byte("\x07laplace\x17sched_next_preempt_call")), "import of laplace.sched_next_preempt_call")
			} else {
				assert.Nil(t, wasm)
			}
		})
	}
}
