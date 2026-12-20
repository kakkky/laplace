package command

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/pkg/testhelper"
)

func TestRunTest(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"root_test.go": {
			`package m`,
			`import "testing"`,
			`func TestRoot(t *testing.T) {}`,
		},
		"a/a_test.go": {
			`package a`,
			`import "testing"`,
			`func TestA1(t *testing.T) { t.Log("a1") }`,
			`func TestA2(t *testing.T) {}`,
		},
		"b/b_test.go": {
			`package b`,
			`import "testing"`,
			`func TestB1(t *testing.T) {}`,
			`func TestB2(t *testing.T) { t.Fatal("boom") }`,
		},
		"c/c.go": {
			`package c`,
		},
		"e/e_test.go": {
			`package e`,
			`import "testing"`,
			`func TestE1(t *testing.T) {`,
			`	t.Run("sub1", func(t *testing.T) {})`,
			`	t.Run("sub2", func(t *testing.T) {})`,
			`}`,
			`func TestE2(t *testing.T) {}`,
		},
		"f/f_test.go": {
			`package f`,
			`import "testing"`,
			`func TestF(t *testing.T) { undefinedThing() }`,
		},
		"g/testdata/x.txt": {
			`hello`,
		},
		"g/g_test.go": {
			`package g`,
			`import (`,
			`	"os"`,
			`	"testing"`,
			`)`,
			`func TestG(t *testing.T) {`,
			`	b, err := os.ReadFile("testdata/x.txt")`,
			`	if err != nil {`,
			`		t.Fatal(err)`,
			`	}`,
			`	t.Logf("%q", b)`,
			`}`,
		},
		"h/h.go": {
			`package h`,
			`// #include <stdlib.h>`,
			`import "C"`,
			`func Abs(x int) int { return int(C.abs(C.int(x))) }`,
		},
		"h/h_test.go": {
			`package h`,
			`import "testing"`,
			`func TestAbs(t *testing.T) { Abs(-1) }`,
		},
		"d/d_test.go": {
			`package d`,
			`func {`,
		},
	})

	for _, tt := range []struct {
		name    string
		args    []string
		wantErr error
		// wantOutput is the lines of the output, with durations replaced by X.XXXs.
		wantOutput []string
	}{
		{
			name: "list",
			args: []string{"-list", ".", "./a"},
			wantOutput: []string{
				"TestA1",
				"TestA2",
				"ok  \tm/a\tX.XXXs",
			},
		},
		{
			name: "default package",
			args: nil,
			wantOutput: []string{
				"ok  \tm\tX.XXXs",
			},
		},
		{
			name: "flags after packages",
			args: []string{"./a", "-v", "-run", "A1"},
			wantOutput: []string{
				"=== RUN   TestA1",
				"    a_test.go:3: a1",
				"--- PASS: TestA1 (X.XXXs)",
				"PASS",
				"ok  \tm/a\tX.XXXs",
			},
		},
		{
			name: "verbose",
			args: []string{"-v", "./a"},
			wantOutput: []string{
				"=== RUN   TestA1",
				"    a_test.go:3: a1",
				"--- PASS: TestA1 (X.XXXs)",
				"=== RUN   TestA2",
				"--- PASS: TestA2 (X.XXXs)",
				"PASS",
				"ok  \tm/a\tX.XXXs",
			},
		},
		{
			name: "run with subtests",
			args: []string{"-v", "-run", "TestE1/sub[1]|TestE2", "./e"},
			wantOutput: []string{
				"=== RUN   TestE1",
				"=== RUN   TestE1/sub1",
				"--- PASS: TestE1 (X.XXXs)",
				"    --- PASS: TestE1/sub1 (X.XXXs)",
				"=== RUN   TestE2",
				"--- PASS: TestE2 (X.XXXs)",
				"PASS",
				"ok  \tm/e\tX.XXXs",
			},
		},
		{
			name: "no tests to run",
			args: []string{"-run", "Nothing", "./a"},
			wantOutput: []string{
				"ok  \tm/a\tX.XXXs [no tests to run]",
			},
		},
		{
			name:    "invalid run",
			args:    []string{"-run", "(", "./a"},
			wantErr: ErrTestsFailed,
			wantOutput: []string{
				"invalid -run \"(\": error parsing regexp: missing closing ): `(`",
				"FAIL\tm/a\tX.XXXs",
				"FAIL",
			},
		},
		{
			name:    "all packages",
			args:    []string{"./..."},
			wantErr: ErrTestsFailed,
			wantOutput: []string{
				"ok  \tm\tX.XXXs",
				"ok  \tm/a\tX.XXXs",
				"--- FAIL: TestB2 (X.XXXs)",
				"    b_test.go:4: boom",
				"FAIL",
				"FAIL\tm/b\tX.XXXs",
				"?   \tm/c\t[no test files]",
				"# m/d",
				"d/d_test.go:2:6: expected 'IDENT', found '{'",
				"FAIL\tm/d [setup failed]",
				"ok  \tm/e\tX.XXXs",
				"# m/f [m/f.test]",
				"f/f_test.go:3:28: undefined: undefinedThing",
				"FAIL\tm/f [build failed]",
				"ok  \tm/g\tX.XXXs",
				"skip\tm/h\tdoes not build for wasip1: m/h uses cgo",
				"FAIL",
			},
		},
		{
			name: "read testdata",
			args: []string{"-v", "./g"},
			wantOutput: []string{
				"=== RUN   TestG",
				"    g_test.go:11: \"hello\\n\"",
				"--- PASS: TestG (X.XXXs)",
				"PASS",
				"ok  \tm/g\tX.XXXs",
			},
		},
		{
			name:    "help",
			args:    []string{"-h"},
			wantErr: ErrInvalidUsage,
		},
		{
			name:    "bad flag before packages",
			args:    []string{"-bogus", "./a"},
			wantErr: ErrInvalidUsage,
		},
		{
			name:    "bad flag after packages",
			args:    []string{"./a", "-bogus"},
			wantErr: ErrInvalidUsage,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			err := runTest(tt.args, workDir, &out)
			require.ErrorIs(t, err, tt.wantErr)
			var want string
			if len(tt.wantOutput) > 0 {
				want = strings.Join(tt.wantOutput, "\n") + "\n"
			}
			assert.Equal(t, want, elapsedRe.ReplaceAllString(out.String(), "X.XXXs"))
		})
	}
}

// elapsedRe matches durations in the output, such as 1.234s and 0.00s.
var elapsedRe = regexp.MustCompile(`\d+\.\d+s`)
