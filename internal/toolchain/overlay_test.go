package toolchain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOverlay(t *testing.T) {
	for _, tt := range []struct {
		name string
		// overlay maps paths under overlay/ to the lines of the files.
		overlay map[string][]string
		// src is the lines of p/p.go in $GOROOT/src.
		src []string
		// want maps the replaced paths, relative to $GOROOT/src, to their lines.
		want    map[string][]string
		wantErr string
	}{
		{
			name: "adds a .txt file",
			overlay: map[string][]string{
				"stdpkg/p/q.go.txt": {
					`package p`,
				},
			},
			want: map[string][]string{
				"p/q.go": {
					`package p`,
				},
			},
		},
		{
			name: "applies a .diff by context, not by line numbers",
			overlay: map[string][]string{
				"stdpkg/p/p.go.diff": {
					`--- a/p.go`,
					`+++ b/p.go`,
					`@@ -1,3 +1,4 @@`,
					` func g() {`,
					`+	y()`,
					` 	x()`,
					` }`,
				},
			},
			src: []string{
				`package p`,
				``,
				`func f() {`,
				`	x()`,
				`}`,
				``,
				`func g() {`,
				`	x()`,
				`}`,
			},
			want: map[string][]string{
				"p/p.go": {
					`package p`,
					``,
					`func f() {`,
					`	x()`,
					`}`,
					``,
					`func g() {`,
					`	y()`,
					`	x()`,
					`}`,
				},
			},
		},
		{
			name: "applies hunks in order",
			overlay: map[string][]string{
				"stdpkg/p/p.go.diff": {
					`@@ -1 +1 @@`,
					`-a`,
					`+A`,
					`@@ -3 +3 @@`,
					`-c`,
					`+C`,
				},
			},
			src: []string{
				`a`,
				`b`,
				`c`,
			},
			want: map[string][]string{
				"p/p.go": {
					`A`,
					`b`,
					`C`,
				},
			},
		},
		{
			name: "takes an empty line as empty context",
			overlay: map[string][]string{
				"stdpkg/p/p.go.diff": {
					`@@ -1,3 +1,3 @@`,
					` a`,
					``,
					`-b`,
					`+B`,
				},
			},
			src: []string{
				`a`,
				``,
				`b`,
			},
			want: map[string][]string{
				"p/p.go": {
					`a`,
					``,
					`B`,
				},
			},
		},
		{
			name: "matches only at a line boundary",
			overlay: map[string][]string{
				"stdpkg/p/p.go.diff": {
					`@@ -2 +2 @@`,
					`-x`,
					`+z`,
				},
			},
			src: []string{
				`ax`,
				`x`,
			},
			want: map[string][]string{
				"p/p.go": {
					`ax`,
					`z`,
				},
			},
		},
		{
			name: "context matches more than once",
			overlay: map[string][]string{
				"stdpkg/p/p.go.diff": {
					`@@ -1 +1,2 @@`,
					` x`,
					`+y`,
				},
			},
			src: []string{
				`a`,
				`x`,
				`b`,
				`x`,
			},
			wantErr: "matches more than once",
		},
		{
			name: "context matches twice, overlapping",
			overlay: map[string][]string{
				"stdpkg/p/p.go.diff": {
					`@@ -1,2 +1,3 @@`,
					` x`,
					` x`,
					`+y`,
				},
			},
			src: []string{
				`x`,
				`x`,
				`x`,
			},
			wantErr: "matches more than once",
		},
		{
			name: "context does not match",
			overlay: map[string][]string{
				"stdpkg/p/p.go.diff": {
					`@@ -1 +1,2 @@`,
					` z`,
					`+y`,
				},
			},
			src: []string{
				`a`,
				`x`,
			},
			wantErr: "does not match",
		},
		{
			name: "no hunks",
			overlay: map[string][]string{
				"stdpkg/p/p.go.diff": {
					`--- a/p.go`,
					`+++ b/p.go`,
				},
			},
			src: []string{
				`a`,
			},
			wantErr: "no hunks",
		},
		{
			name: "unexpected line in diff",
			overlay: map[string][]string{
				"stdpkg/p/p.go.diff": {
					`@@ -1 +1 @@`,
					`?a`,
				},
			},
			src: []string{
				`a`,
			},
			wantErr: "unexpected line",
		},
		{
			name: "unexpected file",
			overlay: map[string][]string{
				"stdpkg/p/p.go.orig": {
					`a`,
				},
			},
			wantErr: "unexpected file",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fsys := fstest.MapFS{}
			for name, lines := range tt.overlay {
				fsys["overlay/"+name] = &fstest.MapFile{Data: []byte(joinLines(lines))}
			}
			orig := overlayFS
			overlayFS = fsys
			t.Cleanup(func() { overlayFS = orig })
			goroot := t.TempDir()
			srcDir := filepath.Join(goroot, "src")
			require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "p"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(srcDir, "p", "p.go"), []byte(joinLines(tt.src)), 0o644))

			overlayPath, err := overlayStdPkg(goroot, t.TempDir())
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)

			b, err := os.ReadFile(overlayPath)
			require.NoError(t, err)
			var overlay overlayJSON
			require.NoError(t, json.Unmarshal(b, &overlay))
			want := map[string]string{}
			for name, lines := range tt.want {
				want[name] = joinLines(lines)
			}
			got := map[string]string{}
			for from, to := range overlay.Replace {
				content, err := os.ReadFile(to)
				require.NoError(t, err)
				got[filepath.ToSlash(strings.TrimPrefix(from, srcDir+string(filepath.Separator)))] = string(content)
			}
			assert.Equal(t, want, got)
		})
	}
}

// joinLines joins lines by newlines, with a final newline.
func joinLines(lines []string) string {
	return strings.Join(lines, "\n") + "\n"
}
