package toolchain

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPatchedFiles(t *testing.T) {
	goroot := goEnv(t, "GOROOT")
	for _, tt := range []struct {
		name     string
		patchDir string
		// wantContains maps files to return, relative to $GOROOT/src, to text they
		// contain if the changes applied: a file added by a .txt, or a file with a
		// .diff applied.
		wantContains map[string]string
	}{
		{
			name:     "the standard library",
			patchDir: "overlay/stdpkg",
			wantContains: map[string]string{
				"runtime/proc.go":               "laplaceDrainGlobal(pp)",
				"runtime/laplace_sched.go":      "func laplaceSchedNextGoroutine(",
				"runtime/laplace_abi_wasip1.go": "//go:wasmimport laplace sched_next_goroutine",
			},
		},
		{
			name:     "the compiler",
			patchDir: "overlay/compiler",
			wantContains: map[string]string{
				"cmd/compile/internal/base/flag.go":    `buildcfg.GOARCH != "wasm"`,
				"cmd/compile/internal/wasm/ssa.go":     "laplaceIsCompareAndZero(v)",
				"cmd/compile/internal/wasm/laplace.go": "func laplaceEmitCompareAndZero(",
				"cmd/internal/obj/wasm/wasmobj.go":     "AI32Or",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files, err := patchedFiles(goroot, tt.patchDir)
			require.NoError(t, err)
			for name, want := range tt.wantContains {
				require.Contains(t, files, name)
				assert.Contains(t, string(files[name]), want, name)
			}
		})
	}
}

func TestWriteOverlay(t *testing.T) {
	for _, tt := range []struct {
		name string
		// files maps paths relative to $GOROOT/src to the lines that replace them.
		files map[string][]string
	}{
		{
			name:  "one file",
			files: map[string][]string{"p/p.go": {`package p`}},
		},
		{
			name: "files in different directories",
			files: map[string][]string{
				"p/p.go":   {`package p`},
				"q/r/r.go": {`package r`},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			goroot, dir := t.TempDir(), t.TempDir()
			files := map[string][]byte{}
			for name, lines := range tt.files {
				files[name] = []byte(joinLines(lines))
			}

			overlayPath, err := writeOverlay(goroot, files, dir)
			require.NoError(t, err)

			// The overlay.json replaces each file in goroot/src with what was written.
			b, err := os.ReadFile(overlayPath)
			require.NoError(t, err)
			var overlay overlayJSON
			require.NoError(t, json.Unmarshal(b, &overlay))
			got := map[string][]string{}
			for from, to := range overlay.Replace {
				content, err := os.ReadFile(to)
				require.NoError(t, err)
				rel, err := filepath.Rel(filepath.Join(goroot, "src"), from)
				require.NoError(t, err)
				got[filepath.ToSlash(rel)] = strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
			}
			assert.Equal(t, tt.files, got)

			// The same files reuse what was written.
			again, err := writeOverlay(goroot, files, dir)
			require.NoError(t, err)
			assert.Equal(t, overlayPath, again)

			// Other files are written anew.
			changed := map[string][]byte{}
			for name, b := range files {
				changed[name] = append(slices.Clone(b), "// changed\n"...)
			}
			other, err := writeOverlay(goroot, changed, dir)
			require.NoError(t, err)
			assert.NotEqual(t, overlayPath, other)
		})
	}
}

// joinLines joins lines by newlines, with a final newline.
func joinLines(lines []string) string {
	return strings.Join(lines, "\n") + "\n"
}

// goEnv returns the value of key that go env of the go command on PATH reports.
func goEnv(t *testing.T, key string) string {
	t.Helper()
	out, err := exec.Command("go", "env", key).Output()
	require.NoError(t, err)
	return strings.TrimSpace(string(out))
}
