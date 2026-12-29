package toolchain

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunCmd(t *testing.T) {
	for _, tt := range []struct {
		name       string
		cmd        *exec.Cmd
		wantStdout string
		// wantErr is the error to return, compared with errors.Is; nil if it should succeed.
		wantErr error
	}{
		{
			name:       "succeeds",
			cmd:        exec.Command("sh", "-c", "echo out"),
			wantStdout: "out\n",
		},
		{
			name:    "exits with a non-zero code",
			cmd:     exec.Command("sh", "-c", "exit 3"),
			wantErr: errCmdFailed,
		},
		{
			name:    "cannot start",
			cmd:     exec.Command("laplace-no-such-command"),
			wantErr: exec.ErrNotFound,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stdout, err := runCmd(tt.cmd)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantStdout, string(stdout))
		})
	}
}
