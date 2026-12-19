// Package simulator runs a wasip1 test binary on wazero.
package simulator

import (
	"bytes"
	"context"
	"errors"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

// Simulator is a test binary ready to run: compiled once, it can be run any
// number of times.
type Simulator struct {
	runtime        wazero.Runtime
	compiledModule wazero.CompiledModule
}

// Result is the outcome of one run of the test binary.
type Result struct {
	Status Status
	// Output is stdout and stderr interleaved in the order they were written.
	Output []byte
}

// Status is how the tests run in the simulator ended.
type Status int

const (
	StatusPassed  Status = iota // exit code 0: all tests passed
	StatusFailed                // exit code 1: a test failed
	StatusAborted               // any other: the tests did not run to the end, as on a panic
)

// New compiles the test binary wasm.
func New(ctx context.Context, wasm []byte) (*Simulator, error) {
	runtime := wazero.NewRuntime(ctx)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, runtime); err != nil {
		runtime.Close(ctx)
		return nil, err
	}
	compiledModule, err := runtime.CompileModule(ctx, wasm)
	if err != nil {
		runtime.Close(ctx)
		return nil, err
	}
	return &Simulator{runtime: runtime, compiledModule: compiledModule}, nil
}

// Run runs the test binary once with args (without the program name). It
// returns an error if the binary stopped (trapped) before exiting with a code;
// the Result then holds the output up to that point.
func (s *Simulator) Run(ctx context.Context, args []string) (Result, error) {
	var out bytes.Buffer
	cfg := wazero.NewModuleConfig().
		// A named module can be instantiated only once at a time in a runtime.
		WithName("").
		WithArgs(append([]string{"test.wasm"}, args...)...).
		WithStdout(&out).
		WithStderr(&out)
	instance, err := s.runtime.InstantiateModule(ctx, s.compiledModule, cfg)
	if instance != nil {
		instance.Close(ctx)
	}
	res := Result{Output: out.Bytes()}
	var exitErr *sys.ExitError
	switch {
	case errors.As(err, &exitErr):
		switch exitErr.ExitCode() {
		case 0:
			res.Status = StatusPassed
		case 1:
			res.Status = StatusFailed
		default:
			res.Status = StatusAborted
		}
		return res, nil
	case err != nil:
		return res, err
	default:
		res.Status = StatusPassed
		return res, nil
	}
}

// Close releases the wazero resources of the Simulator.
func (s *Simulator) Close(ctx context.Context) error {
	return s.runtime.Close(ctx)
}
