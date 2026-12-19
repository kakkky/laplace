package toolchain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew(t *testing.T) {
	for _, tt := range []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{name: "ok"},
		{name: "go fails", env: map[string]string{"GOTOOLCHAIN": "bogus"}, wantErr: `invalid GOTOOLCHAIN "bogus"`},
		{name: "go not found", env: map[string]string{"PATH": ""}, wantErr: "executable file not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			_, err := New(t.TempDir())
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestGoVersion(t *testing.T) {
	tc, err := New(t.TempDir())
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(tc.GoVersion(), "go"), "GoVersion() = %q", tc.GoVersion())
}

// setupTempModule creates a module of go.mod and files (path → content) in a
// temporary directory and returns that directory.
func setupTempModule(t *testing.T, module string, files map[string]string) (workDir string) {
	t.Helper()
	workDir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(workDir, "go.mod"), []byte("module "+module+"\n\ngo 1.27\n"), 0o644))
	for name, content := range files {
		path := filepath.Join(workDir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	return workDir
}
