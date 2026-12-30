package toolchain

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/pkg/testhelper"
)

func TestListDepPackages(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"a/a.go": {
			`package a`,
			`import (`,
			`	"fmt"`,
			`	"m/b"`,
			`)`,
			`func A() { fmt.Println(b.B()) }`,
		},
		"a/a_test.go": {
			`package a`,
			`import (`,
			`	"testing"`,
			`	"m/onlytest"`,
			`)`,
			`func TestA(t *testing.T) { onlytest.F() }`,
		},
		"a/x_test.go": {
			`package a_test`,
			`import (`,
			`	"testing"`,
			`	"m/a"`,
			`)`,
			`func TestX(t *testing.T) { a.A() }`,
		},
		"b/b.go": {
			`package b`,
			`func B() int { return 1 }`,
		},
		"b/b_host.go": {
			`//go:build !wasip1`,
			`package b`,
		},
		"onlytest/onlytest.go": {
			`package onlytest`,
			`func F() {}`,
		},
	})
	tc, err := New(workDir)
	require.NoError(t, err)

	for _, tt := range []struct {
		name   string
		newCmd func(...string) *exec.Cmd
		want   []depPackage
	}{
		{
			name:   "host",
			newCmd: tc.goCmd,
			want: []depPackage{
				{ImportPath: "m/a", GoFiles: []string{"a.go", "a_test.go"}},
				{ImportPath: "m/a_test", GoFiles: []string{"x_test.go"}},
				{ImportPath: "m/b", GoFiles: []string{"b.go", "b_host.go"}},
				{ImportPath: "m/onlytest", GoFiles: []string{"onlytest.go"}},
			},
		},
		{
			name:   "wasip1",
			newCmd: tc.wasip1GoCmd,
			want: []depPackage{
				{ImportPath: "m/a", GoFiles: []string{"a.go", "a_test.go"}},
				{ImportPath: "m/a_test", GoFiles: []string{"x_test.go"}},
				{ImportPath: "m/b", GoFiles: []string{"b.go"}},
				{ImportPath: "m/onlytest", GoFiles: []string{"onlytest.go"}},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deps, err := listDepPackages(tt.newCmd, "m/a")
			require.NoError(t, err)
			assert.Equal(t, tt.want, deps)
		})
	}
}
