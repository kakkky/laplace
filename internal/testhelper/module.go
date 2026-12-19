// Package testhelper provides helpers shared by the tests of laplace.
package testhelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// SetupTempModule creates a module of go.mod and files (path → lines) in a
// temporary directory and returns that directory. Each file is written as its
// lines joined by newlines, with a final newline.
func SetupTempModule(t *testing.T, module string, files map[string][]string) (workDir string) {
	t.Helper()
	workDir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(workDir, "go.mod"), []byte("module "+module+"\n\ngo 1.27\n"), 0o644))
	for name, lines := range files {
		path := filepath.Join(workDir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	}
	return workDir
}
