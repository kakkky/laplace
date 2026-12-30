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
		{name: "ok"},
		{name: "go fails", env: map[string]string{"GOTOOLCHAIN": "bogus"}, wantErr: `invalid GOTOOLCHAIN "bogus"`},
		{name: "go not found", env: map[string]string{"PATH": ""}, wantErr: "executable file not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			_, err := New(t.TempDir())
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestGoVersion(t *testing.T) {
	tc, err := New(t.TempDir())
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(tc.GoVersion(), "go"), "GoVersion() = %q", tc.GoVersion())
}

// --- Supported Go versions ---

func TestIsSupportedGoVersion(t *testing.T) {
	for _, tt := range []struct {
		goversion string
		want      bool
	}{
		{goversion: "go1.27", want: true},
		{goversion: "go1.27.1", want: true},
		{goversion: "go1.26.3", want: false},
		{goversion: "go1.270", want: false},
		{goversion: "devel go1.28-abcdef", want: false},
	} {
		t.Run(tt.goversion, func(t *testing.T) {
			assert.Equal(t, tt.want, IsSupportedGoVersion(tt.goversion))
		})
	}
}

// --- Listing packages ---

func TestListPackages(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"a/a.go": {"package a"},
		"b/b.go": {"package b"},
	})
	tc, err := New(workDir)
	require.NoError(t, err)
	pkgA := Package{ImportPath: "m/a", Dir: filepath.Join(workDir, "a")}
	pkgB := Package{ImportPath: "m/b", Dir: filepath.Join(workDir, "b")}

	for _, tt := range []struct {
		name     string
		patterns []string
		want     []Package
	}{
		{name: "all", patterns: []string{"./..."}, want: []Package{pkgA, pkgB}},
		{name: "one dir", patterns: []string{"./a"}, want: []Package{pkgA}},
		{name: "two dirs", patterns: []string{"./a", "./b"}, want: []Package{pkgA, pkgB}},
		{name: "import path", patterns: []string{"m/..."}, want: []Package{pkgA, pkgB}},
		{
			name:     "missing dir",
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

func TestWasip1IncompatiblePackages(t *testing.T) {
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
	tc, err := New(workDir)
	require.NoError(t, err)

	for _, tt := range []struct {
		importPath string
		want       []Wasip1IncompatiblePackage
	}{
		{importPath: "m/cg", want: []Wasip1IncompatiblePackage{{ImportPath: "m/cg", CgoFiles: []string{"cg.go"}}}},
		{importPath: "m/usesnative", want: []Wasip1IncompatiblePackage{{ImportPath: "m/native", OtherFiles: []string{"native.go"}}}},
		{importPath: "m/plain", want: nil},
	} {
		t.Run(tt.importPath, func(t *testing.T) {
			incompatibles, err := tc.Wasip1IncompatiblePackages(tt.importPath)
			require.NoError(t, err)
			assert.Equal(t, tt.want, incompatibles)
		})
	}
}

// --- Building tests ---

func TestBuildPackageTest(t *testing.T) {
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
			name: "with tests",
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
			name: "preempt call",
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
			name: "cgo",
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
			name: "type error",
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
			name: "syntax error",
			files: map[string][]string{
				"a_test.go": {
					`package m`,
					`func {`,
				},
			},
			wantErr: ErrSetupFailed,
		},
		{
			name: "no tests",
			files: map[string][]string{
				"a.go": {`package m`},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			workDir := testhelper.SetupTempModule(t, "m", tt.files)
			tc, err := New(workDir)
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
