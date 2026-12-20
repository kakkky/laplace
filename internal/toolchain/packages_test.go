package toolchain

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/pkg/testhelper"
)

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
