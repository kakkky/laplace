// Package simulator runs a wasip1 test binary on wazero.
package simulator

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

// Simulator is a test binary ready to run: compiled once, it can be run any
// number of times.
type Simulator struct {
	runtime        wazero.Runtime
	compiledModule wazero.CompiledModule
	// cache holds compiled modules when New is given a CacheDir; nil otherwise.
	cache   wazero.CompilationCache
	workDir string
}

// Config configures a Simulator.
type Config struct {
	// CacheDir, if not empty, stores the compiled module, which is reused the
	// next time the same wasm is compiled.
	CacheDir string
	// WorkDir is the working directory of the test binary: the package
	// directory, as in go test.
	WorkDir string
}

// Result is the outcome of one run of the test binary.
type Result struct {
	Status Status
	// Output is stdout and stderr interleaved in the order they were written.
	Output []byte
	// Fingerprint is the fingerprint of the run, made from the final states of
	// the parts of the world and from the output and status. Runs with the same
	// RunOptions have the same Fingerprint; different ones mean that something
	// the seed does not decide got into the run.
	Fingerprint uint64
}

// Status is how the tests run in the simulator ended.
type Status int

const (
	StatusPassed  Status = iota // exit code 0: all tests passed
	StatusFailed                // exit code 1: a test failed
	StatusAborted               // any other: the tests did not run to the end, as on a panic
)

// New compiles the test binary wasm as cfg says.
func New(ctx context.Context, wasm []byte, cfg Config) (*Simulator, error) {
	s := &Simulator{workDir: cfg.WorkDir}
	runtimeConfig := wazero.NewRuntimeConfig()
	if cfg.CacheDir != "" {
		cache, err := wazero.NewCompilationCacheWithDir(cfg.CacheDir)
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
	if err := registerABI(ctx, s.runtime); err != nil {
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

// RunOptions configures one run of the test binary. The zero value runs all the
// tests with seed 0. RunPattern, ListPattern and Verbose are passed to the test
// binary as flags of the testing package; empty ones are not passed.
type RunOptions struct {
	// Seed decides the randomness the test binary reads: runs with the same
	// options behave the same.
	Seed uint64
	// Strategy names the search strategy that chooses the goroutine to run
	// next: "random" (the default when empty) or "fifo".
	Strategy    string
	RunPattern  string // -test.run: regexp of the tests to run
	ListPattern string // -test.list: regexp of the tests to list without running
	Verbose     bool   // -test.v
}

// Run runs the test binary once as opts says. It returns an error if the binary
// stopped (trapped) before exiting with a code; the Result then holds the
// output up to that point.
func (s *Simulator) Run(ctx context.Context, opts RunOptions) (Result, error) {
	w := newSimulatedWorld(worldOptions{seed: opts.Seed, strategy: opts.Strategy})
	cfg := s.moduleConfig(opts).
		WithStdout(&w.out).
		WithStderr(&w.out).
		WithRandSource(w.rand).
		WithWalltime(w.clock.walltime, clockResolution).
		WithNanotime(w.clock.nanotime, clockResolution).
		WithNanosleep(w.clock.nanosleep).
		WithOsyield(w.clock.osyield)
	instance, err := s.runtime.InstantiateModule(contextWithWorld(ctx, w), s.compiledModule, cfg)
	if instance != nil {
		instance.Close(ctx)
	}
	res := Result{Output: w.out.Bytes()}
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
		err = nil
	case err == nil:
		res.Status = StatusPassed
	}
	res.Fingerprint = w.sumFingerprint(res.Output, res.Status)
	return res, err
}

// Close releases the wazero resources of the Simulator.
func (s *Simulator) Close(ctx context.Context) error {
	err := s.runtime.Close(ctx)
	if s.cache != nil {
		err = errors.Join(err, s.cache.Close(ctx))
	}
	return err
}

// moduleConfig returns the configuration of a run of the test binary as opts
// says, except for the parts that depend on the seed.
func (s *Simulator) moduleConfig(opts RunOptions) wazero.ModuleConfig {
	args := []string{"test.wasm"}
	if opts.RunPattern != "" {
		args = append(args, "-test.run="+opts.RunPattern)
	}
	if opts.ListPattern != "" {
		args = append(args, "-test.list="+opts.ListPattern)
	}
	if opts.Verbose {
		args = append(args, "-test.v")
	}
	cfg := wazero.NewModuleConfig().
		// A named module can be instantiated only once at a time in a runtime.
		WithName("").
		WithArgs(args...).
		// Like Go's misc/wasm/go_wasip1_wasm_exec, expose the host file system
		// and environment as they are. Go on wasip1 takes PWD as its working
		// directory, so PWD alone is set to workDir.
		WithFSConfig(wazero.NewFSConfig().WithDirMount("/", "/"))
	env := os.Environ()
	if s.workDir != "" {
		// WithEnv overwrites a key given again, so PWD becomes workDir whether
		// or not the host has one.
		env = append(env, "PWD="+s.workDir)
	}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			cfg = cfg.WithEnv(k, v)
		}
	}
	return cfg
}
