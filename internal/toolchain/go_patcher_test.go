package toolchain

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGoPatcher_Patch_Goroot checks that in the patched GOROOT only the path to the tools (pkg,
// pkg/tool, GOTOOLDIR) is made of its own directories, and everything else is a symlink to the
// real one.
func TestGoPatcher_Patch_Goroot(t *testing.T) {
	goroot, goToolDir := goEnv(t, "GOROOT"), goEnv(t, "GOTOOLDIR")
	toolDirName := filepath.Base(goToolDir)
	cacheDir := t.TempDir()

	patched, err := newGoPatcher(goroot, goToolDir, cacheDir, newGofileChangeApplier()).patch()
	require.NoError(t, err)
	for _, tt := range []struct {
		name string
		// path is a path in the patched GOROOT.
		path string
		// wantLink is the target of the symlink path should be. If empty, path should be a
		// directory that is not a symlink.
		wantLink string
	}{
		{
			name:     "another tool in GOTOOLDIR: the original",
			path:     filepath.Join("pkg", "tool", toolDirName, "link"),
			wantLink: filepath.Join(goToolDir, "link"),
		},
		{
			name:     "another entry in pkg: the original",
			path:     filepath.Join("pkg", "include"),
			wantLink: filepath.Join(goroot, "pkg", "include"),
		},
		{
			name:     "an entry of the GOROOT: the original",
			path:     "src",
			wantLink: filepath.Join(goroot, "src"),
		},
		{
			name: "pkg on the way to the tools: a directory of its own",
			path: "pkg",
		},
		{
			name: "pkg/tool on the way to the tools: a directory of its own",
			path: filepath.Join("pkg", "tool"),
		},
		{
			name: "GOTOOLDIR: a directory of its own",
			path: filepath.Join("pkg", "tool", toolDirName),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(patched.gorootPath, tt.path)
			if tt.wantLink == "" {
				info, err := os.Lstat(p)
				require.NoError(t, err)
				assert.True(t, info.IsDir(), "a directory")
				return
			}
			target, err := os.Readlink(p)
			require.NoError(t, err)
			assert.Equal(t, tt.wantLink, target)
		})
	}
}

// TestGoPatcher_Patch_Compiler checks that compile in the patched GOROOT points to the compiler
// rebuilt under cacheDir instead of the real one, and that the compiler runs.
func TestGoPatcher_Patch_Compiler(t *testing.T) {
	goroot, goToolDir := goEnv(t, "GOROOT"), goEnv(t, "GOTOOLDIR")
	cacheDir := t.TempDir()

	patched, err := newGoPatcher(goroot, goToolDir, cacheDir, newGofileChangeApplier()).patch()
	require.NoError(t, err)
	compilerPath, err := os.Readlink(filepath.Join(patched.gorootPath, "pkg", "tool", filepath.Base(goToolDir), "compile"))
	require.NoError(t, err)
	rel, err := filepath.Rel(cacheDir, compilerPath)
	require.NoError(t, err)
	assert.True(t, filepath.IsLocal(rel), "the compiler is under cacheDir, not the original")
	out, err := exec.Command(compilerPath, "-V").Output()
	require.NoError(t, err)
	assert.Contains(t, string(out), "compile version", "the compiler runs")
}

// TestGoPatcher_Patch_StdPkgOverlay checks that the overlay of the standard library replaces
// files in the src of the patched GOROOT with ones that have the changes in overlay/stdpkg
// applied.
func TestGoPatcher_Patch_StdPkgOverlay(t *testing.T) {
	goroot, goToolDir := goEnv(t, "GOROOT"), goEnv(t, "GOTOOLDIR")
	cacheDir := t.TempDir()

	patched, err := newGoPatcher(goroot, goToolDir, cacheDir, newGofileChangeApplier()).patch()
	require.NoError(t, err)
	b, err := os.ReadFile(patched.stdPkgOverlayPath)
	require.NoError(t, err)
	var overlay overlayJSON
	require.NoError(t, json.Unmarshal(b, &overlay))
	for _, tt := range []struct {
		name string
		// file is the path, from the src of the patched GOROOT, of the file to replace.
		file string
		// wantContains is a string the replaced content should contain.
		wantContains string
	}{
		{
			name:         "a file changed by a .diff: the hook added",
			file:         "runtime/proc.go",
			wantContains: "laplaceDrainGlobal(pp)",
		},
		{
			name:         "a file added by a .txt: its content",
			file:         "runtime/laplace_sched.go",
			wantContains: "func laplaceSchedNextGoroutine(",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			replacement, ok := overlay.Replace[filepath.Join(patched.gorootPath, "src", filepath.FromSlash(tt.file))]
			require.True(t, ok, "the overlay replaces %s in the patched GOROOT", tt.file)
			content, err := os.ReadFile(replacement)
			require.NoError(t, err)
			assert.Contains(t, string(content), tt.wantContains)
		})
	}
}

// TestGoPatcher_Patch_Reuse checks that the second time reuses what was made and does not rebuild
// the tools.
func TestGoPatcher_Patch_Reuse(t *testing.T) {
	goroot, goToolDir := goEnv(t, "GOROOT"), goEnv(t, "GOTOOLDIR")
	cacheDir := t.TempDir()
	compile := filepath.Join("pkg", "tool", filepath.Base(goToolDir), "compile")

	first, err := newGoPatcher(goroot, goToolDir, cacheDir, newGofileChangeApplier()).patch()
	require.NoError(t, err)
	firstInfo, err := os.Stat(filepath.Join(first.gorootPath, compile))
	require.NoError(t, err)

	again, err := newGoPatcher(goroot, goToolDir, cacheDir, newGofileChangeApplier()).patch()
	require.NoError(t, err)
	againInfo, err := os.Stat(filepath.Join(again.gorootPath, compile))
	require.NoError(t, err)
	assert.Equal(t, first, again, "the same GOROOT and overlay")
	assert.Equal(t, firstInfo.ModTime(), againInfo.ModTime(), "the compiler not built again")
}
