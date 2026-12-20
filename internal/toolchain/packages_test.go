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
			want: []Package{{
				ImportPath: "./nothing",
				Error:      &PackageError{Err: "stat " + filepath.Join(workDir, "nothing") + ": directory not found"},
			}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pkgs, err := tc.ListPackages(tt.patterns)
			require.NoError(t, err)
			assert.Equal(t, tt.want, pkgs)
		})
	}
}
