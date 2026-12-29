// This file holds the changes laplace makes to the Go installation, and how
// they are made: the changes are applied to $GOROOT/src and handed to go build
// -overlay, never written into the installation itself.
//
// The changes live under overlay/stdpkg (to the standard library, built into
// test binaries) and overlay/compiler (to the compiler), each laid out like
// $GOROOT/src. A file ending in .txt is added at its path without the suffix,
// and a file ending in .diff is a unified diff to the existing file at its path
// without the suffix.
//
// A diff is applied by its context, not by its line numbers, so that it keeps
// applying across Go releases as long as the lines around a change are
// unchanged. A hunk whose context does not match exactly once is an error.
// The line numbers in a hunk header (@@ -3455,7 ...) are only a hint at where the
// hunk was in the Go release the diff was made against, and are not used.

package toolchain

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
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

// overlayJSON is the form of the overlay.json given to go build -overlay.
type overlayJSON struct {
	// Replace maps the path of each original file to the path of the file read in its place.
	Replace map[string]string `json:"Replace"`
}

type hunk struct {
	header string
	// old is the text before the hunk (context and removed lines), and new the
	// text after it (context and added lines).
	old, new string
}

// overlayStdPkg applies the changes to the standard library under
// overlay/stdpkg to goroot/src, puts the result under dir in the form go build
// -overlay takes, and returns the path of the overlay.json.
func overlayStdPkg(goroot, dir string) (string, error) {
	files, err := patchedFiles(goroot, "overlay/stdpkg")
	if err != nil {
		return "", err
	}
	return writeOverlay(goroot, files, dir)
}

// overlayCompiler applies the changes to the compiler under overlay/compiler to
// goroot/src, puts the result under dir in the form go build -overlay takes,
// and returns the path of the overlay.json.
func overlayCompiler(goroot, dir string) (string, error) {
	files, err := patchedFiles(goroot, "overlay/compiler")
	if err != nil {
		return "", err
	}
	return writeOverlay(goroot, files, dir)
}

// patchedFiles returns the files of goroot/src with the patches under patchDir
// applied, keyed by slash-separated path.
func patchedFiles(goroot, patchDir string) (map[string][]byte, error) {
	srcDir := filepath.Join(goroot, "src")
	files := map[string][]byte{}
	err := fs.WalkDir(embeddedOverlay, patchDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(embeddedOverlay, p)
		if err != nil {
			return err
		}
		ext := path.Ext(p)
		// target is the path to replace, relative to $GOROOT/src.
		target := strings.TrimSuffix(strings.TrimPrefix(p, patchDir+"/"), ext)
		switch ext {
		case ".txt":
			files[target] = b
		case ".diff":
			orig, err := os.ReadFile(filepath.Join(srcDir, filepath.FromSlash(target)))
			if err != nil {
				return err
			}
			text, err := applyDiff(string(orig), string(b))
			if err != nil {
				return fmt.Errorf("%s: %w", target, err)
			}
			files[target] = []byte(text)
		default:
			return fmt.Errorf("unexpected file %s", p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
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

// applyDiff applies the hunks of a unified diff to text one after the other.
// The context and removed lines of each hunk must occur in text exactly once,
// starting at a line boundary.
func applyDiff(text, diff string) (string, error) {
	hunks, err := parseHunks(diff)
	if err != nil {
		return "", err
	}
	for _, h := range hunks {
		// Searching for "\n"+old in "\n"+text finds only matches at a line boundary.
		padded, needle := "\n"+text, "\n"+h.old
		at := strings.Index(padded, needle)
		if at < 0 {
			return "", fmt.Errorf("hunk %q does not match", h.header)
		}
		if strings.Contains(padded[at+1:], needle) {
			return "", fmt.Errorf("hunk %q matches more than once", h.header)
		}
		text = text[:at] + h.new + text[at+len(h.old):]
	}
	return text, nil
}

func parseHunks(diff string) ([]hunk, error) {
	var hunks []hunk
	for _, line := range strings.Split(strings.TrimSuffix(diff, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			hunks = append(hunks, hunk{header: line})
		case len(hunks) == 0, strings.HasPrefix(line, `\`):
			// a file header (--- a/..., +++ b/...) or "\ No newline at end of file"
		case line == "", line[0] == ' ':
			// An empty line is an empty context line whose leading space an editor removed.
			h := &hunks[len(hunks)-1]
			h.old += strings.TrimPrefix(line, " ") + "\n"
			h.new += strings.TrimPrefix(line, " ") + "\n"
		case line[0] == '-':
			hunks[len(hunks)-1].old += line[1:] + "\n"
		case line[0] == '+':
			hunks[len(hunks)-1].new += line[1:] + "\n"
		default:
			return nil, fmt.Errorf("unexpected line in diff: %q", line)
		}
	}
	if len(hunks) == 0 {
		return nil, fmt.Errorf("no hunks in diff")
	}
	return hunks, nil
}
