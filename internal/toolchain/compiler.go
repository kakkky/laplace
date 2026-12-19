package toolchain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// withPatchedCompiler returns the installation with its compiler built with
// compilerChanges. It is a GOROOT of symlinks to this one, except for the
// compiler, so its go command compiles every package with that compiler: the
// go command offers no way to use another compiler for some packages only.
func (t *Toolchain) withPatchedCompiler() (*Toolchain, error) {
	overlay, err := t.writeOverlay(compilerChanges())
	if err != nil {
		return nil, err
	}
	path, err := t.buildCompiler(overlay)
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256([]byte(path))
	root := filepath.Join(t.cache, "goroot-"+hex.EncodeToString(h[:8]))
	c := *t
	c.goroot = root
	// Overlays name the files of a GOROOT by path, so this installation
	// needs its own.
	c.cache = root + "-cache"
	if _, err := os.Stat(root); err == nil {
		return &c, nil
	}
	tmp, err := os.MkdirTemp(t.cache, "goroot.tmp-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	compiler := filepath.Join("pkg", "tool", t.toolDir, "compile")
	if err := linkTree(t.goroot, tmp, ".", compiler, path); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, root); err != nil {
		if _, statErr := os.Stat(root); statErr != nil {
			return nil, err
		}
		// another laplace process made it first
	}
	return &c, nil
}

// buildCompiler returns the path to cmd/compile built with the sources of
// overlay, building it on first use.
func (t *Toolchain) buildCompiler(overlay string) (string, error) {
	h := sha256.Sum256([]byte(overlay))
	dir := filepath.Join(t.cache, "compiler-"+hex.EncodeToString(h[:8]))
	bin := filepath.Join(dir, "compile")
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "compile.tmp-")
	if err != nil {
		return "", err
	}
	f.Close()
	tmp := f.Name()
	defer os.Remove(tmp)
	cmd := t.goCmd("build", "-overlay="+overlay, "-o", tmp, "cmd/compile")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building the compiler: %v\n%s", err, out)
	}
	return bin, os.Rename(tmp, bin)
}

// linkTree makes dst/rel mirror src/rel with symlinks, except that the file
// at replace points to with.
func linkTree(src, dst, rel, replace, with string) error {
	if err := os.MkdirAll(filepath.Join(dst, rel), 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(src, rel))
	if err != nil {
		return err
	}
	for _, e := range entries {
		r := filepath.Join(rel, e.Name())
		switch {
		case r == replace:
			err = os.Symlink(with, filepath.Join(dst, r))
		case strings.HasPrefix(replace, r+string(filepath.Separator)):
			err = linkTree(src, dst, r, replace, with)
		default:
			err = os.Symlink(filepath.Join(src, r), filepath.Join(dst, r))
		}
		if err != nil {
			return err
		}
	}
	return nil
}
