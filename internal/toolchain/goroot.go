package toolchain

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
)

// swapGoroot makes under cacheDir a GOROOT to use in place of goroot, and
// returns its path. It is made of symlinks to goroot, except that the compile
// in GOTOOLDIR points to compilerPath. The go command offers no way to choose the
// compiler and always runs the compile in GOTOOLDIR, so the whole GOROOT is
// swapped. The installation itself is never written to. The GOROOT is reused if
// it already exists in cacheDir.
func swapGoroot(goroot, goToolDir, compilerPath, cacheDir string) (string, error) {
	// Name the GOROOT by compilerPath, and reuse it if it exists: another compiler
	// gives another GOROOT.
	h := sha256.Sum256([]byte(compilerPath))
	name := "goroot-" + hex.EncodeToString(h[:8])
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
	// way to compile (pkg, pkg/tool and pkg/tool/<GOHOSTOS>_<GOHOSTARCH>) are made,
	// and everything else is a symlink to goroot: the contents of a directory
	// linked as a whole are those of goroot, so a directory holding compile cannot
	// be one.
	pkgDir := filepath.Join(goroot, "pkg")                              // goroot/pkg
	pkgToolDir := filepath.Join(pkgDir, "tool")                         // goroot/pkg/tool
	goToolDirName := filepath.Base(goToolDir)                           // <GOHOSTOS>_<GOHOSTARCH>, such as darwin_arm64
	swappedPkgDir := filepath.Join(tmpDir, "pkg")                       // swapped/pkg
	swappedPkgToolDir := filepath.Join(swappedPkgDir, "tool")           // swapped/pkg/tool
	swappedGoToolDir := filepath.Join(swappedPkgToolDir, goToolDirName) // swapped/pkg/tool/<GOHOSTOS>_<GOHOSTARCH>
	swappedCompile := filepath.Join(swappedGoToolDir, "compile")        // swapped/pkg/tool/<GOHOSTOS>_<GOHOSTARCH>/compile

	// In the GOROOT: link all but pkg, and make pkg.
	if err := linkEntries(goroot, tmpDir, "pkg"); err != nil {
		return "", err
	}
	if err := os.Mkdir(swappedPkgDir, 0o755); err != nil {
		return "", err
	}

	// In pkg: link all but tool, and make tool.
	if err := linkEntries(pkgDir, swappedPkgDir, "tool"); err != nil {
		return "", err
	}
	if err := os.Mkdir(swappedPkgToolDir, 0o755); err != nil {
		return "", err
	}

	// In pkg/tool: link all but <GOHOSTOS>_<GOHOSTARCH>, and make it.
	if err := linkEntries(pkgToolDir, swappedPkgToolDir, goToolDirName); err != nil {
		return "", err
	}
	if err := os.Mkdir(swappedGoToolDir, 0o755); err != nil {
		return "", err
	}

	// In GOTOOLDIR: link all but compile, and point compile to compilerPath.
	if err := linkEntries(goToolDir, swappedGoToolDir, "compile"); err != nil {
		return "", err
	}
	if err := os.Symlink(compilerPath, swappedCompile); err != nil {
		return "", err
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

// linkEntries makes in dst a symlink to each entry of src, except the one named
// skip.
func linkEntries(src, dst, skip string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == skip {
			continue
		}
		if err := os.Symlink(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
