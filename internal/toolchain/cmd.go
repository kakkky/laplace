package toolchain

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"

	"github.com/kakkky/laplace/internal/pkg/errs"
)

// errCmdFailed reports that a command exited with a non-zero code. Its message
// is the stderr of the command.
var errCmdFailed = errs.New("command failed")

// goCmd returns the go command of this installation.
func (t *Toolchain) goCmd(args ...string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(t.goroot, "bin", "go"), args...)
	cmd.Dir = t.workDir
	// Without GOTOOLCHAIN=local, the go command could switch to another Go
	// version following the go.mod in workDir, and differ from what New found.
	// GOROOT is set so that the swapped GOROOT is used even if the GOROOT in the
	// environment points to the installation.
	cmd.Env = append(cmd.Environ(), "GOTOOLCHAIN=local", "GOROOT="+t.goroot)
	cmd.Env = append(cmd.Env, "GOCACHE="+t.goCache)
	return cmd
}

// wasip1GoCmd returns the go command of this installation targeting wasip1.
func (t *Toolchain) wasip1GoCmd(args ...string) *exec.Cmd {
	cmd := t.goCmd(args...)
	cmd.Env = append(cmd.Env, "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	return cmd
}

// runCmd runs cmd and returns its stdout. If cmd exits with a non-zero code, it
// returns the stdout and an errCmdFailed error, whose message is the stderr, or
// "exit status N" if the stderr is empty.
func runCmd(cmd *exec.Cmd) (stdout []byte, err error) {
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	if err := cmd.Run(); err != nil {
		if errors.As(err, new(*exec.ExitError)) {
			msg := string(bytes.TrimSpace(errBuf.Bytes()))
			if msg == "" {
				msg = err.Error()
			}
			return outBuf.Bytes(), errCmdFailed.With(msg)
		}
		return nil, err
	}
	return outBuf.Bytes(), nil
}
