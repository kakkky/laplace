package toolchain

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGofileChangeApplier_Apply checks that a .txt file is added as it is and a .diff is applied
// to the Go source. What matters is that when a new Go version changes the source from what the
// .diff expects, the .diff is not applied in the wrong place but gives an error. The contents of
// files are all written as lists of lines and joined with newlines in t.Run (with a newline after
// the last line too).
func TestGofileChangeApplier_Apply(t *testing.T) {
	// change is the content of a gofileChange written line by line. If original is nil, there is no
	// original source.
	type change struct {
		file     string
		content  []string
		original []string
	}
	// procGo is $GOROOT/src/runtime/proc.go before the .diff is applied (a shortened runqget).
	procGo := []string{
		"func runqget(pp *p) *g {",
		"	next := pp.runnext",
		"	return next",
		"}",
	}
	for _, tt := range []struct {
		name    string
		changes []change
		want    map[string][]string
		// wantErr is a string the error should contain. It is empty if apply should succeed. The error
		// also contains the name of the file the change was applied to.
		wantErr string
	}{
		{
			name: "a .txt file: added as it is",
			changes: []change{
				{file: "runtime/laplace_sched.go.txt", content: []string{"package runtime"}},
			},
			want: map[string][]string{
				"runtime/laplace_sched.go": {"package runtime"},
			},
		},
		{
			name: "a .txt and a .diff: both returned",
			changes: []change{
				{file: "runtime/laplace_sched.go.txt", content: []string{"package runtime"}},
				{file: "runtime/proc.go.diff", content: []string{"@@ -1 +1 @@", "-a", "+b"}, original: []string{"a"}},
			},
			want: map[string][]string{
				"runtime/laplace_sched.go": {"package runtime"},
				"runtime/proc.go":          {"b"},
			},
		},
		{
			name: "a hunk: the hook added",
			changes: []change{
				{
					file: "runtime/proc.go.diff",
					content: []string{
						"--- a/runtime/proc.go",
						"+++ b/runtime/proc.go",
						"@@ -1,3 +1,4 @@",
						" func runqget(pp *p) *g {",
						"+	laplaceHook(pp)",
						" 	next := pp.runnext",
						" 	return next",
					},
					original: procGo,
				},
			},
			want: map[string][]string{
				"runtime/proc.go": {
					"func runqget(pp *p) *g {",
					"	laplaceHook(pp)",
					"	next := pp.runnext",
					"	return next",
					"}",
				},
			},
		},
		{
			name: "two hunks: applied one after the other",
			changes: []change{
				{
					file: "runtime/proc.go.diff",
					content: []string{
						"@@ -1,2 +1,3 @@",
						" func runqget(pp *p) *g {",
						"+	laplaceHook(pp)",
						" 	next := pp.runnext",
						"@@ -3,2 +4,2 @@",
						"-	return next",
						"+	return laplaceChoose(next)",
						" }",
					},
					original: procGo,
				},
			},
			want: map[string][]string{
				"runtime/proc.go": {
					"func runqget(pp *p) *g {",
					"	laplaceHook(pp)",
					"	next := pp.runnext",
					"	return laplaceChoose(next)",
					"}",
				},
			},
		},
		{
			name: "a missing final newline marker: ignored",
			changes: []change{
				{
					file: "runtime/proc.go.diff",
					content: []string{
						"@@ -3,2 +3,2 @@",
						"-	return next",
						"+	return laplaceChoose(next)",
						" }",
						`\ No newline at end of file`,
					},
					original: procGo,
				},
			},
			want: map[string][]string{
				"runtime/proc.go": {
					"func runqget(pp *p) *g {",
					"	next := pp.runnext",
					"	return laplaceChoose(next)",
					"}",
				},
			},
		},
		{
			name: "an empty line: an empty context line, as an editor leaves it",
			changes: []change{
				{
					file: "runtime/proc.go.diff",
					content: []string{
						"@@ -1,3 +1,4 @@",
						" func runqget(pp *p) *g {",
						"",
						"+	laplaceHook(pp)",
						" 	return nil",
					},
					original: []string{
						"func runqget(pp *p) *g {",
						"",
						"	return nil",
						"}",
					},
				},
			},
			want: map[string][]string{
				"runtime/proc.go": {
					"func runqget(pp *p) *g {",
					"",
					"	laplaceHook(pp)",
					"	return nil",
					"}",
				},
			},
		},
		{
			name: "the source changed in a new Go version: an error",
			changes: []change{
				{
					file: "runtime/proc.go.diff",
					content: []string{
						"@@ -1,2 +1,3 @@",
						" func runqget(pp *p) *g {",
						"+	laplaceHook(pp)",
						" 	next := pp.runnext",
					},
					original: []string{
						"func runqget(pp *p) (gp *g, inheritTime bool) {",
						"	next := pp.runnext",
						"}",
					},
				},
			},
			wantErr: "does not match",
		},
		{
			name: "the lines only in the middle of a line: an error",
			changes: []change{
				{
					file:     "runtime/proc.go.diff",
					content:  []string{"@@ -1 +1 @@", "-pp.runnext", "+laplaceNext(pp)"},
					original: []string{"	x := pp.runnext"},
				},
			},
			wantErr: "does not match",
		},
		{
			name: "the lines found twice: an error, not knowing where to apply",
			changes: []change{
				{
					file:     "runtime/proc.go.diff",
					content:  []string{"@@ -1 +1,2 @@", "+	laplaceHook(pp)", " 	next := pp.runnext"},
					original: []string{"	next := pp.runnext", "	next := pp.runnext"},
				},
			},
			wantErr: "matches more than once",
		},
		{
			name: "a line that is not part of a diff: an error",
			changes: []change{
				{
					file:     "runtime/proc.go.diff",
					content:  []string{"@@ -1 +1 @@", "?func runqget(pp *p) *g {"},
					original: procGo,
				},
			},
			wantErr: "unexpected line in diff",
		},
		{
			name: "a .diff without the file to change: an error",
			changes: []change{
				{file: "runtime/proc.go.diff", content: []string{"@@ -1 +1 @@", "-a", "+b"}},
			},
			wantErr: "no file to change",
		},
		{
			name: "an unknown extension: an error",
			changes: []change{
				{file: "runtime/proc.go.patch", content: []string{"x"}},
			},
			wantErr: "unexpected file runtime/proc.go.patch",
		},
		{
			name: "file headers only: an error",
			changes: []change{
				{
					file:     "runtime/proc.go.diff",
					content:  []string{"--- a/runtime/proc.go", "+++ b/runtime/proc.go"},
					original: procGo,
				},
			},
			wantErr: "no hunks in diff",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var changes []gofileChange
			for _, c := range tt.changes {
				gc := gofileChange{file: c.file, content: []byte(strings.Join(c.content, "\n") + "\n")}
				if c.original != nil {
					gc.original = []byte(strings.Join(c.original, "\n") + "\n")
				}
				changes = append(changes, gc)
			}
			files, err := newGofileChangeApplier().apply(changes)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				assert.ErrorContains(t, err, "runtime/proc.go", "the error names the file")
				return
			}
			require.NoError(t, err)
			want := map[string][]byte{}
			for target, lines := range tt.want {
				want[target] = []byte(strings.Join(lines, "\n") + "\n")
			}
			assert.Equal(t, want, files)
		})
	}
}
