// This file holds everything laplace changes in the Go installation, and
// how: the changes are applied to $GOROOT/src and presented to go build
// -overlay, never written into the installation itself.
//
// The changes live under overlay/, laid out like $GOROOT/src: a file ending in
// .txt is added at its path without the suffix, and a file ending in .diff is
// a unified diff to the file at its path without the suffix. A tag before the
// suffix limits a file to an option: .race and .norace to TestBuild.Race being
// on or off, and .disk to TestBuild.Disk. Files without a tag are always used.
//
// The changes to the runtime, net and syscall packages are hooks that hand
// every nondeterministic decision of the test binary to the host through the
// ABI of package simulator (abi.go); both sides must agree on the names and
// signatures of the functions of the "laplace" wasm module. The changes under
// overlay/cmd are to the compiler.
//
// A diff is applied by its context, not by its line numbers, so that it keeps
// applying across Go releases as long as the lines around a change are
// unchanged; a hunk whose context does not match exactly once is an error.

package toolchain

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// changes are changes to $GOROOT/src, keyed by slash-separated path.
type changes struct {
	// files are added.
	files map[string][]byte
	// diffs are unified diffs to existing files, applied in order.
	diffs map[string][][]byte
}

type hunk struct {
	header string
	lines  []string // with their ' ', '-' or '+' prefix
}

// stdChanges returns the changes to the standard library for a test binary.
func stdChanges(race, disk bool) changes {
	tags := map[string]bool{"race": race, "norace": !race, "disk": disk}
	return collect(func(name string) bool { return !strings.HasPrefix(name, "cmd/") }, tags)
}

// compilerChanges returns the changes to cmd/compile: the ones the flags of
// compileFlags need, and a workaround for wazero miscompiling comparisons
// with 0 that every build needs.
func compilerChanges() changes {
	return collect(func(name string) bool { return strings.HasPrefix(name, "cmd/") }, nil)
}

// compileFlags returns the flags for compiling the user's packages with the
// compiler changed by compilerChanges, or nil if they need none. Call
// preemption hooks function prologues; access preemption and the race
// detector use the compiler's race instrumentation as interleaving points.
func compileFlags(preempt Preempt, race bool) []string {
	var f []string
	if preempt >= PreemptCall {
		f = append(f, "-d=maymorestack=runtime.laplaceMayMoreStack")
	}
	if preempt == PreemptAccess || race {
		// checkptr is implied by -race and only slows things down here.
		f = append(f, "-race", "-d=checkptr=0")
	}
	return f
}

// writeOverlay applies c to the sources of t and writes the changed files
// plus an overlay.json for go build -overlay into a cache directory specific
// to c. It returns the overlay.json path.
func (t *Toolchain) writeOverlay(c changes) (string, error) {
	dir := filepath.Join(t.cache, "overlay-"+c.hash())
	srcDir := filepath.Join(t.goroot, "src")
	patched := map[string]string{}
	for _, name := range sortedKeys(c.diffs) {
		b, err := os.ReadFile(filepath.Join(srcDir, filepath.FromSlash(name)))
		if err != nil {
			return "", err
		}
		text := string(b)
		for _, d := range c.diffs[name] {
			if text, err = applyDiff(text, string(d)); err != nil {
				return "", fmt.Errorf("%s: %w", name, err)
			}
		}
		patched[name] = text
	}
	added := c.files

	// dir is content-addressed, so an existing complete
	// directory can be reused. Files are written to a temporary directory and
	// renamed into place so that concurrent laplace processes never see a
	// half-written overlay.
	overlay := filepath.Join(dir, "overlay.json")
	if _, err := os.Stat(overlay); err == nil {
		return overlay, nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), filepath.Base(dir)+".tmp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	replace := map[string]string{}
	write := func(name string, b []byte) error {
		rel := filepath.Join("src", filepath.FromSlash(name))
		out := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			return err
		}
		replace[filepath.Join(srcDir, filepath.FromSlash(name))] = filepath.Join(dir, rel)
		return nil
	}
	for name, s := range patched {
		if err := write(name, []byte(s)); err != nil {
			return "", err
		}
	}
	for name, b := range added {
		if err := write(name, b); err != nil {
			return "", err
		}
	}

	js, err := json.MarshalIndent(map[string]any{"Replace": replace}, "", "\t")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(tmp, "overlay.json"), js, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dir); err != nil {
		if _, statErr := os.Stat(overlay); statErr == nil {
			return overlay, nil // another process won the race
		}
		return "", err
	}
	return overlay, nil
}

// hash identifies c, so that caches built from it are invalidated when the
// changes change.
func (c changes) hash() string {
	h := sha256.New()
	for _, name := range sortedKeys(c.files) {
		fmt.Fprintf(h, "file %s\x00%s\x00", name, c.files[name])
	}
	for _, name := range sortedKeys(c.diffs) {
		for _, d := range c.diffs[name] {
			fmt.Fprintf(h, "diff %s\x00%s\x00", name, d)
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// applyDiff applies the hunks of a unified diff to text one after the other.
// Each hunk's old lines (context and removed lines) must occur exactly once
// in text, starting at a line boundary.
func applyDiff(text, diff string) (string, error) {
	hunks, err := parseHunks(diff)
	if err != nil {
		return "", err
	}
	for _, h := range hunks {
		old, new := h.old(), h.new()
		at := -1
		for i := 0; ; {
			j := strings.Index(text[i:], old)
			if j < 0 {
				break
			}
			j += i
			if j == 0 || text[j-1] == '\n' {
				if at >= 0 {
					return "", fmt.Errorf("hunk %q matches more than once", h.header)
				}
				at = j
			}
			i = j + 1
		}
		if at < 0 {
			return "", fmt.Errorf("hunk %q does not match", h.header)
		}
		text = text[:at] + new + text[at+len(old):]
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
			// file header (--- a/..., +++ b/...) or "\ No newline at end of file"
		case line == "":
			// an empty context line whose leading space an editor removed
			hunks[len(hunks)-1].lines = append(hunks[len(hunks)-1].lines, " ")
		case strings.ContainsRune(" -+", rune(line[0])):
			hunks[len(hunks)-1].lines = append(hunks[len(hunks)-1].lines, line)
		default:
			return nil, fmt.Errorf("unexpected line in diff: %q", line)
		}
	}
	if len(hunks) == 0 {
		return nil, fmt.Errorf("no hunks in diff")
	}
	return hunks, nil
}

// old is the text a hunk replaces: its context and removed lines.
func (h hunk) old() string { return h.text('+') }

// new is the text a hunk puts in place: its context and added lines.
func (h hunk) new() string { return h.text('-') }

// text returns the lines of the hunk without those marked skip.
func (h hunk) text(skip byte) string {
	var b strings.Builder
	for _, l := range h.lines {
		if l[0] != skip {
			b.WriteString(l[1:])
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

//go:embed overlay
var overlayFS embed.FS

// collect collects the files under overlay/ whose path matches and whose
// tag, if any, is on.
func collect(match func(name string) bool, tags map[string]bool) changes {
	c := changes{files: map[string][]byte{}, diffs: map[string][][]byte{}}
	fs.WalkDir(overlayFS, "overlay", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, isFile := strings.CutSuffix(strings.TrimPrefix(p, "overlay/"), ".txt")
		name, isDiff := strings.CutSuffix(name, ".diff")
		if !isFile && !isDiff {
			panic("toolchain: unexpected file " + p)
		}
		for tag, on := range tags {
			if base, ok := strings.CutSuffix(name, "."+tag); ok {
				if !on {
					return nil
				}
				name = base
			}
		}
		if !match(name) {
			return nil
		}
		b, err := overlayFS.ReadFile(p)
		if isFile {
			c.files[name] = b
		} else {
			// fs.WalkDir visits names in order, so a file's untagged diff
			// comes before its tagged ones.
			c.diffs[name] = append(c.diffs[name], b)
		}
		return err
	})
	return c
}
