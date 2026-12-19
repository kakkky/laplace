// Package simulator runs a wasip1 test binary in a world where every source of
// nondeterminism (scheduling, time, randomness, network and disk) is decided
// by laplace from a single seed.
package simulator

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

// Simulator is a test binary loaded for simulation: compiled once, it can be
// run any number of times, at the same time, each run an execution decided
// by its seed.
type Simulator struct {
	cfg  Config
	wasm []byte
	rt   wazero.Runtime
	mod  wazero.CompiledModule
	// interpreted, made on first use, runs the same binary on wazero's
	// interpreter (see Interpreted).
	interpreted *Simulator
	interpreter bool
	// gated is set when the test calls laplace.SetupComplete, which delays
	// fault injection until setup is done.
	gated bool
	// baselines caches the length of a baseline run per test arguments, for
	// strategies that need it.
	mu        sync.Mutex
	baselines map[string]int
	// restartAware is set when the test calls laplace.Restarted, which is
	// the condition for injecting crashes.
	restartAware bool
}

// Run is one execution of the test binary.
type Run struct {
	Seed uint64
	// Args are passed to the test binary after the program name.
	Args []string
	// Baseline takes the default scheduling decisions and injects no faults,
	// for runs that must not be explored, such as listing the tests.
	Baseline bool
}

type Config struct {
	// Strategy is one of Strategies, and PCTDepth the depth of pct.
	Strategy string
	PCTDepth int
	Preempt  Preempt
	Faults   Faults
	// Dir is the package directory, the test's working directory.
	Dir string
	// Timeout bounds the real time of one run. A run that exceeds it is
	// reported as hung, with the goroutines the guest prints when asked to
	// stop, or without them when it never reaches a scheduling decision.
	Timeout time.Duration
	// Trace records a timeline of decisions and output.
	Trace bool
	// CacheDir, if set, persists compiled wasm across invocations.
	CacheDir string
}

// Preempt is where goroutines may be switched. The test binary must have
// been built with the matching instrumentation.
type Preempt int

const (
	PreemptSync Preempt = iota
	PreemptCall
	PreemptAccess
)

// Faults selects the kinds of faults the host may inject.
type Faults struct {
	Net, Disk, Crash, Clock bool
}

// Progress is what a hung run did in the last stretch of real time before it
// was stopped. Virtual time running ahead of real time means the guest was
// mostly idle, woken by timers only; behind it, the guest was busy.
type Progress struct {
	Real    time.Duration
	Virtual time.Duration
	Steps   int
}

// Idle reports whether virtual time ran ahead of real time: the goroutines
// were waiting and only timers kept the run going, as in a deadlock kept
// alive by a ticker.
func (p *Progress) Idle() bool { return p.Virtual > p.Real }

type Result struct {
	Seed     uint64
	ExitCode int
	Output   []byte
	// Hung is set when the run exceeded Config.Timeout. Output then ends
	// with the goroutines of the guest when it could print them, and
	// Progress tells how it spent its last stretch before the stop.
	Hung     bool
	Progress *Progress
	// Err is set when the module trapped or the host failed.
	Err error
	// Steps counts scheduling decisions; Hash identifies the whole sequence
	// of decisions, so two runs with the same seed must have the same Hash.
	Steps    int
	Hash     [8]byte
	Faults   map[string]int
	Asserts  map[string]*Assert
	Restarts int
	Trace    []Event
}

// Assert aggregates calls to laplace.Sometimes and laplace.Reachable with the
// same message.
type Assert struct {
	Kind    string // "sometimes" or "reachable"
	Message string
	Hits    int
	Trues   int
}

type Event struct {
	Time int64 // virtual nanoseconds since the start of the run
	Kind string
	Text string
}

type executionKey struct{}

// New compiles the test binary wasm for the host.
func New(ctx context.Context, wasm []byte, cfg Config) (*Simulator, error) {
	if _, ok := strategies[cfg.Strategy]; !ok {
		return nil, fmt.Errorf("unknown strategy %q", cfg.Strategy)
	}
	return newSimulator(ctx, wasm, cfg, false)
}

func newSimulator(ctx context.Context, wasm []byte, cfg Config, interpreter bool) (*Simulator, error) {
	rc := wazero.NewRuntimeConfig()
	if interpreter {
		rc = wazero.NewRuntimeConfigInterpreter()
	}
	rc = rc.WithCloseOnContextDone(true)
	if cfg.CacheDir != "" && !interpreter {
		cc, err := wazero.NewCompilationCacheWithDir(filepath.Join(cfg.CacheDir, "wazero"))
		if err == nil {
			rc = rc.WithCompilationCache(cc)
		}
	}
	rt := wazero.NewRuntimeWithConfig(ctx, rc)
	sim := &Simulator{cfg: cfg, wasm: wasm, rt: rt, interpreter: interpreter, baselines: map[string]int{}}
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return nil, err
	}
	if err := sim.instantiateABI(ctx); err != nil {
		return nil, err
	}
	var err error
	sim.mod, err = rt.CompileModule(ctx, wasm)
	if err != nil {
		rt.Close(ctx)
		return nil, err
	}
	for _, fn := range sim.mod.ImportedFunctions() {
		mod, name, _ := fn.Import()
		if mod != "laplace" {
			continue
		}
		switch name {
		case "setup_complete":
			sim.gated = true
		case "restarted":
			sim.restartAware = true
		}
	}
	return sim, nil
}

// Run executes the test binary once, with the scheduling decisions of the
// strategy for run.Seed.
func (sim *Simulator) Run(ctx context.Context, run Run) *Result {
	if run.Baseline {
		return sim.run(ctx, run, fifo{})
	}
	opt := strategyOptions{depth: sim.cfg.PCTDepth}
	if needsBaseline(sim.cfg.Strategy) {
		opt.steps = sim.baseline(ctx, run.Args)
	}
	return sim.run(ctx, run, strategies[sim.cfg.Strategy](run.Seed, opt))
}

func (sim *Simulator) Close(ctx context.Context) error {
	if sim.interpreted != nil {
		sim.interpreted.Close(ctx)
	}
	return sim.rt.Close(ctx)
}

// Interpreted returns a Simulator of the same binary and Config that runs it
// on wazero's interpreter instead of its compiler. Its runs are many times
// slower, but a result that differs from the same run of sim means that
// wazero's compiler changed what the binary does, as it did when it
// miscompiled comparisons with 0. It is made on first use.
func (sim *Simulator) Interpreted(ctx context.Context) (*Simulator, error) {
	sim.mu.Lock()
	defer sim.mu.Unlock()
	if sim.interpreter {
		return sim, nil
	}
	if sim.interpreted == nil {
		isim, err := newSimulator(ctx, sim.wasm, sim.cfg, true)
		if err != nil {
			return nil, err
		}
		sim.interpreted = isim
	}
	return sim.interpreted, nil
}

func (r *Result) Failed() bool { return r.ExitCode != 0 || r.Hung || r.Err != nil }

// run executes the test binary once with the decisions of sched.
func (sim *Simulator) run(ctx context.Context, run Run, sched scheduler) *Result {
	e := newExecution(sim, run, sched)
	res := &Result{Seed: run.Seed, Faults: e.faultCounts, Asserts: e.asserts}
	for {
		code, hung, err := sim.instance(ctx, e)
		res.ExitCode, res.Hung, res.Err = code, hung, err
		if !e.crashed {
			break
		}
		// The instance was killed by an injected crash: restart it on the
		// same disk, which loses writes that were not synced.
		res.Restarts++
		e.restart()
	}
	res.Progress = e.progress
	res.Output = e.out.bytes()
	res.Steps = e.steps
	copy(res.Hash[:], e.hash.Sum(nil))
	res.Trace = e.events
	return res
}

// baseline returns the number of scheduling points of a baseline run with
// args, measured once.
func (sim *Simulator) baseline(ctx context.Context, args []string) int {
	key := strings.Join(args, "\x00")
	sim.mu.Lock()
	defer sim.mu.Unlock()
	steps, ok := sim.baselines[key]
	if !ok {
		steps = sim.run(ctx, Run{Args: args, Baseline: true}, fifo{}).Steps
		sim.baselines[key] = steps
	}
	return steps
}

// progressWindow is the stretch before Config.Timeout that Result.Progress
// describes.
func progressWindow(timeout time.Duration) time.Duration {
	return min(10*time.Second, timeout/2)
}

// stopGrace is how long a run that exceeded Config.Timeout has to print its
// goroutines before it is cut off.
const stopGrace = 10 * time.Second

func (sim *Simulator) instance(ctx context.Context, e *execution) (code int, hung bool, err error) {
	if sim.cfg.Timeout > 0 {
		// At the timeout the guest is asked, at its next scheduling decision,
		// to print its goroutines and end. A loop that never reaches one is
		// cut off a little later.
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		mark := time.AfterFunc(sim.cfg.Timeout-progressWindow(sim.cfg.Timeout), func() { e.mark.Store(true) })
		defer mark.Stop()
		ask := time.AfterFunc(sim.cfg.Timeout, func() { e.stop.Store(true) })
		defer ask.Stop()
		cut := time.AfterFunc(sim.cfg.Timeout+stopGrace, cancel)
		defer cut.Stop()
	}
	ctx = context.WithValue(ctx, executionKey{}, e)
	cfg := e.moduleConfig()
	mod, err := sim.rt.InstantiateModule(ctx, sim.mod, cfg)
	if mod != nil {
		mod.Close(context.Background())
	}
	if e.crashed {
		return 0, false, nil
	}
	if e.stopped {
		return 1, true, nil
	}
	var exit *sys.ExitError
	switch {
	case err == nil:
		return 0, false, nil
	case errors.As(err, &exit):
		if exit.ExitCode() == sys.ExitCodeDeadlineExceeded || ctx.Err() != nil {
			return 1, true, nil
		}
		return int(exit.ExitCode()), false, nil
	case ctx.Err() != nil:
		return 1, true, nil
	default:
		return 2, false, err
	}
}
