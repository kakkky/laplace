// Logic: applies the changes in overlay/ to the Go source in $GOROOT/src. A .txt file is added as
// it is, and a .diff is applied to the original source.
//
// A diff is applied by its context, not by its line numbers, so that it keeps
// applying across Go releases as long as the lines around a change are
// unchanged. A hunk whose context does not match exactly once is an error.
// The line numbers in a hunk header (@@ -3455,7 ...) are only a hint at where the
// hunk was in the Go release the diff was made against, and are not used.

package toolchain

import (
	"fmt"
	"path"
	"strings"
)

// gofileChangeApplier applies changes to Go source files.
type gofileChangeApplier struct{}

// gofileChange is one change file in overlay.
type gofileChange struct {
	// file is the path of the change file from overlay/<dir> (slash-separated). A .txt is a file
	// to add at the path without its extension (such as runtime/laplace_sched.go.txt). A .diff is
	// a unified diff to apply to the original source at the path without its extension (such as
	// runtime/proc.go.diff).
	file    string
	content []byte
	// original is the original source at the path of file without its extension. It is nil if
	// there is none.
	original []byte
}

type hunk struct {
	header string
	// old is the text before the hunk (context and removed lines), and new the
	// text after it (context and added lines).
	old, new string
}

func newGofileChangeApplier() *gofileChangeApplier {
	return &gofileChangeApplier{}
}

// apply applies changes and returns the changed files by their paths from $GOROOT/src (the paths
// of the change files without their extensions).
func (a *gofileChangeApplier) apply(changes []gofileChange) (map[string][]byte, error) {
	files := map[string][]byte{}
	for _, c := range changes {
		ext := path.Ext(c.file)
		target := strings.TrimSuffix(c.file, ext)
		switch ext {
		case ".txt":
			files[target] = c.content
		case ".diff":
			if c.original == nil {
				return nil, fmt.Errorf("%s: no file to change", target)
			}
			text, err := applyDiff(string(c.original), string(c.content))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", target, err)
			}
			files[target] = []byte(text)
		default:
			return nil, fmt.Errorf("unexpected file %s", c.file)
		}
	}
	return files, nil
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
