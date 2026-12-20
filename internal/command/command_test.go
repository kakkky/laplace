package command

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRun(t *testing.T) {
	for _, tt := range []struct {
		name         string
		args         []string
		wantExitCode int
		wantStdout   string
		wantStderr   string
	}{
		{name: "no args", args: nil, wantExitCode: exitInvalidUsage, wantStderr: "laplace: no command given"},
		{name: "unknown", args: []string{"bogus"}, wantExitCode: exitInvalidUsage, wantStderr: `laplace: unknown command "bogus"`},
		{name: "version", args: []string{"version"}, wantExitCode: exitSuccess, wantStdout: "laplace "},
		{name: "help", args: []string{"help"}, wantExitCode: exitSuccess, wantStdout: "Usage:"},
		{name: "-h", args: []string{"-h"}, wantExitCode: exitSuccess, wantStdout: "Usage:"},
		{name: "help test", args: []string{"help", "test"}, wantExitCode: exitSuccess, wantStdout: "usage: laplace test"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exitCode := Run(tt.args, &stdout, &stderr)
			assert.Equal(t, tt.wantExitCode, exitCode)
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if tt.wantStderr == "" {
				assert.Empty(t, stderr.String())
			}
		})
	}
}
