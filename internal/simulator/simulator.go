// Orchestrator: the flow of compiling the test binary, making and running the simulated world for
// each seed, and summarizing the results.

// Package simulator runs a wasip1 test binary on wazero.
package simulator

import (
	"context"
	"time"
)

// Simulator is a test binary ready to run: compiled once, it can be run any
// number of times.
type Simulator struct {
	runtime *wasmRuntime
}

// Config configures a Simulator.
type Config struct {
	// CacheDir, if not empty, stores the compiled module, which is reused the
	// next time the same wasm is compiled.
	CacheDir string
	// WorkDir is the working directory of the test binary: the package
	// directory, as in go test.
	WorkDir string
	// RunTimeout is the real time one run may take. A run that exceeds it is stopped with the
	// stacks of all goroutines printed by the guest, and ends with StatusStopped. Zero means no
	// limit. The guest stops at its next scheduling decision, so code that never reaches one,
	// such as a loop without function calls or synchronization points, does not stop.
	RunTimeout time.Duration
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
	// Progress is how a run with StatusStopped went just before it stopped. It is nil for a
	// run that did not stop.
	Progress *Progress
}

// Status is how the tests run in the simulator ended.
type Status int

const (
	StatusPassed  Status = iota // exit code 0: all tests passed
	StatusFailed                // exit code 1: a test failed
	StatusAborted               // any other: the tests did not run to the end, as on a panic
	StatusStopped               // stopped for exceeding Config.RunTimeout
)

// New compiles the test binary wasm as cfg says.
func New(ctx context.Context, wasm []byte, cfg Config) (*Simulator, error) {
	runtime, err := newWasmRuntime(ctx, wasm, cfg.CacheDir, cfg.WorkDir, cfg.RunTimeout, newABI())
	if err != nil {
		return nil, err
	}
	return &Simulator{runtime: runtime}, nil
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
	status, err := s.runtime.run(ctx, w, opts)
	res := Result{Status: status, Output: w.out.Bytes(), Progress: w.watchdog.progress()}
	res.Fingerprint = w.sumFingerprint(res.Output, res.Status)
	return res, err
}

// Close releases the wazero resources of the Simulator.
func (s *Simulator) Close(ctx context.Context) error {
	return s.runtime.close(ctx)
}
