// Adapter: prepares the Go patched by laplace in the cache directory. It makes, by reading and
// writing files and with go build, a GOROOT that uses tools rebuilt with the changes in
// overlay/tools, and an overlay of the standard library with the changes in overlay/stdpkg
// applied. It never writes to the real Go installation. Deciding how to apply the changes is left
// to the gofileChangeApplier received in new.
//
// The changes live under overlay/stdpkg (to the standard library, built into
// test binaries) and overlay/tools (to the tools, such as the compiler), each
// laid out like $GOROOT/src. A file ending in .txt is added at its path without
// the suffix, and a file ending in .diff is a unified diff to the existing file
// at its path without the suffix. They are applied to $GOROOT/src and handed to
// go build -overlay. How a change is applied is in gofile_change_applier.go.

package toolchain

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// embeddedOverlay is overlay/, embedded in laplace.
//
//go:embed overlay
var embeddedOverlay embed.FS

// goPatcher prepares the patched Go.
type goPatcher struct {
	// goroot and goToolDir are the GOROOT and GOTOOLDIR of the real Go installation.
	goroot    string
	goToolDir string
	// cacheDir is the directory where what is made is put and reused from the next time on.
	cacheDir string
	// cmd is the go command of the real Go. Its working directory is cacheDir. It is made in new.
	cmd     *goCommander
	applier *gofileChangeApplier
}

// patchedGo is what is needed to use the Go patched by laplace, as prepared by goPatcher.
type patchedGo struct {
	// gorootPath is the GOROOT that uses the patched tools. The go command is run with this GOROOT.
	gorootPath string
	// stdPkgOverlayPath is the path of the overlay.json that patches the standard library in
	// gorootPath/src.
	stdPkgOverlayPath string
	// goCachePath is the GOCACHE used only for the go command of gorootPath.
	goCachePath string
}

// overlayJSON is the form of the overlay.json given to go build -overlay.
type overlayJSON struct {
	// Replace maps the path of each original file to the path of the file read in its place.
	Replace map[string]string `json:"Replace"`
}

func newGoPatcher(goroot, goToolDir, cacheDir string, applier *gofileChangeApplier) *goPatcher {
	return &goPatcher{
		goroot:    goroot,
		goToolDir: goToolDir,
		cacheDir:  cacheDir,
		// cacheDir is outside the user's module, so go build runs there without go.mod or go.work
		// getting in the way.
		cmd:     newGoCommander(goCommanderConfig{goroot: goroot, workDir: cacheDir}),
		applier: applier,
	}
}

// patch prepares the patched Go. Everything it makes is put under cacheDir, and reused if it is
// already there.
func (p *goPatcher) patch() (patchedGo, error) {
	// The GOROOT with patched tools, so that the go command runs with the patched compiler.
	goroot, err := p.patchTools()
	if err != nil {
		return patchedGo{}, err
	}
	// The overlay that patches the standard library, so that the test binary is built with the
	// patched runtime. The go command runs with the patched GOROOT, so the overlay points to its src.
	stdPkgOverlayPath, err := p.overlay(goroot, "overlay/stdpkg")
	if err != nil {
		return patchedGo{}, fmt.Errorf("standard library: overlay: %w", err)
	}
	return patchedGo{
		gorootPath:        goroot,
		stdPkgOverlayPath: stdPkgOverlayPath,
		// The patched compiler reports the same version as the original one, so
		// the go command cannot tell their results apart in the build cache.
		// Without a cache of its own, the results of the original compiler
		// would be used as they are.
		goCachePath: goroot + "-gocache",
	}, nil
}

// patchTools makes a GOROOT that uses tools rebuilt with the changes in overlay/tools, and returns
// its path. For now only the compiler is rebuilt. To patch other tools too, add a buildPatchedXxx
// for each of them and add it to tools. The changes in overlay/tools/cmd/internal take effect
// only in the tools that import them and are rebuilt. Tools that are not rebuilt (cmd/asm and
// cmd/link) are used as they are.
func (p *goPatcher) patchTools() (string, error) {
	// Make the overlay with the changes to the tools applied.
	toolsOverlay, err := p.overlay(p.goroot, "overlay/tools")
	if err != nil {
		return "", fmt.Errorf("tools: overlay: %w", err)
	}
	compilerPath, err := p.buildPatchedCompiler(toolsOverlay)
	if err != nil {
		return "", fmt.Errorf("compiler: %w", err)
	}
	// Assemble the GOROOT that uses the rebuilt tools. tools maps the names of tools in GOTOOLDIR
	// to the paths of the rebuilt tools.
	tools := map[string]string{"compile": compilerPath}
	goroot, err := gorootWithTools(p.goroot, p.goToolDir, tools, p.cacheDir)
	if err != nil {
		return "", fmt.Errorf("goroot: %w", err)
	}
	return goroot, nil
}

// overlay applies the changes in changesDir to goroot/src, writes under cacheDir the overlay.json
// to pass to go build -overlay, and returns its path.
func (p *goPatcher) overlay(goroot, changesDir string) (string, error) {
	changes, err := readChanges(goroot, changesDir)
	if err != nil {
		return "", err
	}
	files, err := p.applier.apply(changes)
	if err != nil {
		return "", err
	}
	return writeOverlay(goroot, files, p.cacheDir)
}

// readChanges reads the change files under changesDir as gofileChanges. If the original source
// exists in goroot/src at the path of a change file without its extension, it is read and added
// too.
func readChanges(goroot, changesDir string) ([]gofileChange, error) {
	srcDir := filepath.Join(goroot, "src")
	var changes []gofileChange
	err := fs.WalkDir(embeddedOverlay, changesDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := fs.ReadFile(embeddedOverlay, p)
		if err != nil {
			return err
		}
		file := strings.TrimPrefix(p, changesDir+"/")
		original, err := os.ReadFile(filepath.Join(srcDir, filepath.FromSlash(strings.TrimSuffix(file, path.Ext(file)))))
		switch {
		case err == nil:
		case errors.Is(err, fs.ErrNotExist):
			// A change that adds a file has no original.
			original = nil
		default:
			return err
		}
		changes = append(changes, gofileChange{file: file, content: content, original: original})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changes, nil
}

// writeOverlay writes files and an overlay.json that puts them in place in
// goroot/src under dir, and returns the path of the overlay.json. They go into
// a directory named by files and goroot, which is reused if it already exists.
func writeOverlay(goroot string, files map[string][]byte, dir string) (string, error) {
	// overlay.json holds absolute paths into goroot, so goroot is hashed too.
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", goroot)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "%s\x00%s\x00", name, files[name])
	}
	outDir := filepath.Join(dir, "overlay-"+hex.EncodeToString(h.Sum(nil)[:8]))
	overlayPath := filepath.Join(outDir, "overlay.json")
	if _, err := os.Stat(overlayPath); err == nil {
		return overlayPath, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// Write to a temporary directory and rename it into place, so that laplace
	// processes running at the same time never see a half-written overlay.
	tmpDir, err := os.MkdirTemp(dir, filepath.Base(outDir)+".tmp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	srcDir := filepath.Join(goroot, "src")
	replace := map[string]string{}
	for name, b := range files {
		rel := filepath.Join("src", filepath.FromSlash(name))
		out := filepath.Join(tmpDir, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			return "", err
		}
		replace[filepath.Join(srcDir, filepath.FromSlash(name))] = filepath.Join(outDir, rel)
	}
	overlayData, err := json.MarshalIndent(overlayJSON{Replace: replace}, "", "\t")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "overlay.json"), overlayData, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmpDir, outDir); err != nil {
		if _, statErr := os.Stat(overlayPath); statErr == nil {
			// Another laplace process won the race with the same contents.
			return overlayPath, nil
		}
		return "", err
	}
	return overlayPath, nil
}

// buildPatchedCompiler builds cmd/compile with the overlay at overlayPath and
// returns the path of the executable, which is put under cacheDir. The compiler
// is reused if it already exists in cacheDir.
func (p *goPatcher) buildPatchedCompiler(overlayPath string) (string, error) {
	// The path of the overlay.json depends on the changes and GOROOT, so either
	// changing gives another compiler.
	h := sha256.Sum256([]byte(overlayPath))
	compilerPath := filepath.Join(p.cacheDir, "compiler-"+hex.EncodeToString(h[:8]), "compile")
	if _, err := os.Stat(compilerPath); err == nil {
		return compilerPath, nil
	}
	if err := os.MkdirAll(filepath.Dir(compilerPath), 0o755); err != nil {
		return "", err
	}
	// Build into a temporary file and rename it into place, so that laplace
	// processes running at the same time never see a half-written compiler.
	f, err := os.CreateTemp(filepath.Dir(compilerPath), "compile.tmp-")
	if err != nil {
		return "", err
	}
	f.Close()
	defer os.Remove(f.Name())
	// p.cmd runs in cacheDir, outside any module, so that the go.mod or go.work
	// of the user's module does not get in the way.
	if _, err := p.cmd.run(targetHost, "build", "-overlay", overlayPath, "-o", f.Name(), "cmd/compile"); err != nil {
		return "", fmt.Errorf("go build cmd/compile: %w", err)
	}
	return compilerPath, os.Rename(f.Name(), compilerPath)
}

// gorootWithTools makes under cacheDir a GOROOT to use in place of goroot, and
// returns its path. It is made of symlinks to goroot, except that each tool in
// GOTOOLDIR named in tools points to the path tools maps it to. The go command
// offers no way to choose the tools and always runs those in GOTOOLDIR, so the
// whole GOROOT is swapped. The installation itself is never written to. The
// GOROOT is reused if it already exists in cacheDir.
func gorootWithTools(goroot, goToolDir string, tools map[string]string, cacheDir string) (string, error) {
	// Name the GOROOT by the tools, and reuse it if it exists: other tools give
	// another GOROOT.
	h := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		fmt.Fprintf(h, "%s\x00%s\x00", name, tools[name])
	}
	name := "goroot-" + hex.EncodeToString(h.Sum(nil)[:8])
	swapped := filepath.Join(cacheDir, name)
	if _, err := os.Stat(swapped); err == nil {
		return swapped, nil
	}
	// Build in a temporary directory and rename it into place, so that laplace
	// processes running at the same time never see a half-built GOROOT.
	tmpDir, err := os.MkdirTemp(cacheDir, name+".tmp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	// GOTOOLDIR is goroot/pkg/tool/<GOHOSTOS>_<GOHOSTARCH>. The directories on the
	// way to the tools (pkg, pkg/tool and pkg/tool/<GOHOSTOS>_<GOHOSTARCH>) are made,
	// and everything else is a symlink to goroot: the contents of a directory
	// linked as a whole are those of goroot, so a directory holding a tool cannot
	// be one.
	pkgDir := filepath.Join(goroot, "pkg")                              // goroot/pkg
	pkgToolDir := filepath.Join(pkgDir, "tool")                         // goroot/pkg/tool
	goToolDirName := filepath.Base(goToolDir)                           // <GOHOSTOS>_<GOHOSTARCH>, such as darwin_arm64
	swappedPkgDir := filepath.Join(tmpDir, "pkg")                       // swapped/pkg
	swappedPkgToolDir := filepath.Join(swappedPkgDir, "tool")           // swapped/pkg/tool
	swappedGoToolDir := filepath.Join(swappedPkgToolDir, goToolDirName) // swapped/pkg/tool/<GOHOSTOS>_<GOHOSTARCH>

	// In the GOROOT: link all but pkg, and make pkg.
	if err := linkEntries(goroot, tmpDir, map[string]bool{"pkg": true}); err != nil {
		return "", err
	}
	if err := os.Mkdir(swappedPkgDir, 0o755); err != nil {
		return "", err
	}

	// In pkg: link all but tool, and make tool.
	if err := linkEntries(pkgDir, swappedPkgDir, map[string]bool{"tool": true}); err != nil {
		return "", err
	}
	if err := os.Mkdir(swappedPkgToolDir, 0o755); err != nil {
		return "", err
	}

	// In pkg/tool: link all but <GOHOSTOS>_<GOHOSTARCH>, and make it.
	if err := linkEntries(pkgToolDir, swappedPkgToolDir, map[string]bool{goToolDirName: true}); err != nil {
		return "", err
	}
	if err := os.Mkdir(swappedGoToolDir, 0o755); err != nil {
		return "", err
	}

	// In GOTOOLDIR: link all but the tools, and point each tool to its path.
	skip := map[string]bool{}
	for name := range tools {
		skip[name] = true
	}
	if err := linkEntries(goToolDir, swappedGoToolDir, skip); err != nil {
		return "", err
	}
	for name, path := range tools {
		if err := os.Symlink(path, filepath.Join(swappedGoToolDir, name)); err != nil {
			return "", err
		}
	}

	// Rename the GOROOT into place. If another laplace process made it first, the
	// rename fails, but that GOROOT is the same and is used.
	if err := os.Rename(tmpDir, swapped); err != nil {
		if _, statErr := os.Stat(swapped); statErr != nil {
			return "", err
		}
	}
	return swapped, nil
}

// linkEntries makes in dst a symlink to each entry of src, except those named in
// skip.
func linkEntries(src, dst string, skip map[string]bool) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if skip[e.Name()] {
			continue
		}
		if err := os.Symlink(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
