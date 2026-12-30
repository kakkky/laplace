// Adapter: builds and runs go commands.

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

// buildTarget is the platform the go command builds for.
type buildTarget int

const (
	// targetHost is the GOOS / GOARCH of the machine laplace runs on (the host). Nothing is
	// given to the go command.
	targetHost buildTarget = iota
	// targetGuest is wasip1 (GOOS=wasip1, GOARCH=wasm) for the test binary run on wazero (the
	// guest).
	targetGuest
)

// goCommander runs the go command with a fixed GOROOT and working directory.
type goCommander struct {
	cfg goCommanderConfig
}

// goCommanderConfig is the settings of a goCommander. Empty fields are not given.
type goCommanderConfig struct {
	// goroot is the GOROOT of the Go to use. If empty, the go in PATH is used as it is (following
	// GOTOOLCHAIN).
	goroot string
	// goCache is GOCACHE. If empty, go's default is kept.
	goCache string
	// workDir is the working directory of the go command. Package patterns and go.mod are
	// resolved from here.
	workDir string
}

func newGoCommander(cfg goCommanderConfig) *goCommander {
	return &goCommander{cfg: cfg}
}

// run runs the go command for target with args and returns its stdout. If it ends with a nonzero
// exit code, run returns the stdout and an errCmdFailed error whose message is the stderr
// ("exit status N" if the stderr is empty).
func (c *goCommander) run(target buildTarget, args ...string) (stdout []byte, err error) {
	cmd := c.command(target, args...)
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

// command builds the go command for target with args.
func (c *goCommander) command(target buildTarget, args ...string) *exec.Cmd {
	bin := "go"
	var env []string
	if c.cfg.goroot != "" {
		bin = filepath.Join(c.cfg.goroot, "bin", "go")
		// Without GOTOOLCHAIN=local, the go command could switch to another Go
		// version following the go.mod in workDir. GOROOT is set so that this
		// GOROOT is used even if the GOROOT in the environment points elsewhere.
		env = append(env, "GOTOOLCHAIN=local", "GOROOT="+c.cfg.goroot)
	}
	if c.cfg.goCache != "" {
		env = append(env, "GOCACHE="+c.cfg.goCache)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = c.cfg.workDir
	cmd.Env = append(cmd.Environ(), env...)
	switch target {
	case targetHost:
	case targetGuest:
		cmd.Env = append(cmd.Env, "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	}
	return cmd
}
