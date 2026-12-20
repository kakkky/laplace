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
	// cache holds compiled modules when New is given a cacheDir; nil otherwise.
	cache wazero.CompilationCache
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

// New compiles the test binary wasm. If cacheDir is not empty, the compiled
// module is stored there and reused the next time the same wasm is compiled.
func New(ctx context.Context, wasm []byte, cacheDir string) (*Simulator, error) {
	s := &Simulator{}
	runtimeConfig := wazero.NewRuntimeConfig()
	if cacheDir != "" {
		cache, err := wazero.NewCompilationCacheWithDir(cacheDir)
		if err != nil {
			return nil, err
		}
		s.cache = cache
		runtimeConfig = runtimeConfig.WithCompilationCache(cache)
	}
	s.runtime = wazero.NewRuntimeWithConfig(ctx, runtimeConfig)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, s.runtime); err != nil {
		s.Close(ctx)
		return nil, err
	}
	compiledModule, err := s.runtime.CompileModule(ctx, wasm)
	if err != nil {
		s.Close(ctx)
		return nil, err
	}
	s.compiledModule = compiledModule
	return s, nil
}

// TestFlags are the flags passed to the test binary (the testing package).
// Empty ones are not passed.
type TestFlags struct {
	Run     string // -test.run: regexp of the tests to run
	List    string // -test.list: regexp of the tests to list without running
	Verbose bool   // -test.v
}

// args returns f as arguments of the test binary, without the program name.
func (f TestFlags) args() []string {
	var args []string
	if f.Run != "" {
		args = append(args, "-test.run="+f.Run)
	}
	if f.List != "" {
		args = append(args, "-test.list="+f.List)
	}
	if f.Verbose {
		args = append(args, "-test.v")
	}
	return args
}

// Run runs the test binary once with flags. It returns an error if the binary
// stopped (trapped) before exiting with a code; the Result then holds the
// output up to that point.
func (s *Simulator) Run(ctx context.Context, flags TestFlags) (Result, error) {
	var out bytes.Buffer
	cfg := wazero.NewModuleConfig().
		// A named module can be instantiated only once at a time in a runtime.
		WithName("").
		WithArgs(append([]string{"test.wasm"}, flags.args()...)...).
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
	err := s.runtime.Close(ctx)
	if s.cache != nil {
		err = errors.Join(err, s.cache.Close(ctx))
	}
	return err
}
