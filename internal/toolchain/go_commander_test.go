package toolchain

import (
	"io/fs"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGoCommander_Run checks with the values of go env that the go command runs as the settings
// and target say. It also checks the error when go fails.
func TestGoCommander_Run(t *testing.T) {
	t.Parallel()
	goroot := goEnv(t, "GOROOT")
	workDir := t.TempDir()
	goCache := t.TempDir()
	for _, tt := range []struct {
		name   string
		cfg    goCommanderConfig
		target buildTarget
		// key is the environment variable to read with go env.
		key  string
		want string
		// wantErr is the error that should be returned (compared with errors.Is). It is nil if run
		// should succeed.
		wantErr error
	}{
		{
			name:   "the host: the GOOS of the machine",
			cfg:    goCommanderConfig{workDir: workDir},
			target: targetHost,
			key:    "GOOS",
			want:   runtime.GOOS,
		},
		{
			name:   "the guest: GOOS of wasip1",
			cfg:    goCommanderConfig{workDir: workDir},
			target: targetGuest,
			key:    "GOOS",
			want:   "wasip1",
		},
		{
			name:   "a GOROOT: GOROOT passed to go",
			cfg:    goCommanderConfig{goroot: goroot, workDir: workDir},
			target: targetHost,
			key:    "GOROOT",
			want:   goroot,
		},
		{
			name:   "no GOROOT: GOTOOLCHAIN as the user sets it",
			cfg:    goCommanderConfig{workDir: workDir},
			target: targetHost,
			key:    "GOTOOLCHAIN",
			want:   goEnv(t, "GOTOOLCHAIN"),
		},
		{
			name:   "a GOROOT: GOTOOLCHAIN=local passed to go",
			cfg:    goCommanderConfig{goroot: goroot, workDir: workDir},
			target: targetHost,
			key:    "GOTOOLCHAIN",
			want:   "local",
		},
		{
			name:   "a GOCACHE: that GOCACHE",
			cfg:    goCommanderConfig{goCache: goCache, workDir: workDir},
			target: targetHost,
			key:    "GOCACHE",
			want:   goCache,
		},
		{
			name:    "go exits with a non-zero code: errCmdFailed",
			cfg:     goCommanderConfig{workDir: workDir},
			target:  targetHost,
			key:     "-laplace-no-such-flag",
			wantErr: errCmdFailed,
		},
		{
			name:    "a GOROOT without go: not found, as the go of that GOROOT is run",
			cfg:     goCommanderConfig{goroot: t.TempDir(), workDir: workDir},
			target:  targetHost,
			key:     "GOOS",
			wantErr: fs.ErrNotExist,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stdout, err := newGoCommander(tt.cfg).run(tt.target, "env", tt.key)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, strings.TrimSpace(string(stdout)))
		})
	}
}

// goEnv returns the value of key that go env of the go command on PATH reports.
func goEnv(t *testing.T, key string) string {
	t.Helper()
	out, err := exec.Command("go", "env", key).Output()
	require.NoError(t, err)
	return strings.TrimSpace(string(out))
}
