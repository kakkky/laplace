package toolchain

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGoListParser_ParseDeps(t *testing.T) {
	for _, tt := range []struct {
		name string
		// goListOutput is the output of go list -deps -test -json (one package per line).
		goListOutput []string
		want         []depPackage
		// wantErr is whether an error should be returned.
		wantErr bool
	}{
		{
			name: "the standard library: left out",
			goListOutput: []string{
				`{"ImportPath":"fmt","Standard":true,"GoFiles":["print.go"]}`,
				`{"ImportPath":"m/a","GoFiles":["a.go"]}`,
			},
			want: []depPackage{
				{ImportPath: "m/a", GoFiles: []string{"a.go"}},
			},
		},
		{
			name: "the main package of go test: left out",
			goListOutput: []string{
				`{"ImportPath":"m/a.test","GoFiles":["_testmain.go"]}`,
				`{"ImportPath":"m/a","GoFiles":["a.go"]}`,
			},
			want: []depPackage{
				{ImportPath: "m/a", GoFiles: []string{"a.go"}},
			},
		},
		{
			name: "a package recompiled for the tests after the original: in place of it",
			goListOutput: []string{
				`{"ImportPath":"m/a","GoFiles":["a.go"]}`,
				`{"ImportPath":"m/a [m/a.test]","GoFiles":["a.go","a_test.go"]}`,
			},
			want: []depPackage{
				{ImportPath: "m/a", GoFiles: []string{"a.go", "a_test.go"}},
			},
		},
		{
			name: "a package recompiled for the tests before the original: still in place of it",
			goListOutput: []string{
				`{"ImportPath":"m/a [m/a.test]","GoFiles":["a.go","a_test.go"]}`,
				`{"ImportPath":"m/a","GoFiles":["a.go"]}`,
			},
			want: []depPackage{
				{ImportPath: "m/a", GoFiles: []string{"a.go", "a_test.go"}},
			},
		},
		{
			name: "packages out of order: sorted by import path",
			goListOutput: []string{
				`{"ImportPath":"m/b","GoFiles":["b.go"]}`,
				`{"ImportPath":"m/a","GoFiles":["a.go"],"CgoFiles":["c.go"]}`,
			},
			want: []depPackage{
				{ImportPath: "m/a", GoFiles: []string{"a.go"}, CgoFiles: []string{"c.go"}},
				{ImportPath: "m/b", GoFiles: []string{"b.go"}},
			},
		},
		{
			name:         "output that is not JSON: an error",
			goListOutput: []string{`{"ImportPath":`},
			wantErr:      true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newGoListParser().parseDeps([]byte(strings.Join(tt.goListOutput, "\n")))
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
