package simulator

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/fnv"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// execution is the state of one run: the decisions taken so far, the clock, the
// faults and the disk, which survives injected crashes.
type execution struct {
	sim   *Simulator
	args  []string
	seed  uint64
	sched scheduler

	yield, net, crash *rng

	clock       clock
	steps       int
	hash        hash.Hash
	hashBuf     []byte
	faultCounts map[string]int
	asserts     map[string]*Assert
	events      []Event
	out         output

	setupDone bool
	restarted bool
	crashed   bool
	// crashAt is the crash point (counted by points) at which the process
	// crashes, or 0.
	crashAt int
	points  int

	netFaults netFaults
	fs        *fsys

	// stop is set when the run exceeded Config.Timeout. The next
	// scheduling decision then asks the guest to print its goroutines and
	// end, and stopped records that it was asked.
	stop    atomic.Bool
	stopped bool
	// mark is set a little before the timeout. The next scheduling decision
	// records the progress then, in marked, to tell at the stop how the run
	// spent its last stretch.
	mark     atomic.Bool
	marked   *progressMark
	progress *Progress
}

type progressMark struct {
	real  time.Time
	now   int64
	steps int
}

// output collects the guest's stdout and stderr, and the timeline when
// tracing.
type output struct {
	mu  sync.Mutex
	buf []byte
	e   *execution
}

func executionFrom(ctx context.Context) *execution { return ctx.Value(executionKey{}).(*execution) }

func newExecution(sim *Simulator, run Run, sched scheduler) *execution {
	seed := run.Seed
	e := &execution{
		sim:         sim,
		seed:        seed,
		args:        run.Args,
		yield:       newRNG(seed, streamYield),
		net:         newRNG(seed, streamNet),
		crash:       newRNG(seed, streamCrash),
		hash:        fnv.New64a(),
		faultCounts: map[string]int{},
		asserts:     map[string]*Assert{},
		setupDone:   !sim.gated,
	}
	e.clock = newClock(e, sim.cfg.Faults.Clock && !run.Baseline)
	e.sched = sched
	e.netFaults = newNetFaults(e.net, sim.cfg.Faults.Net && !run.Baseline)
	e.fs = newFS(e, sim.cfg.Faults.Disk && !run.Baseline)
	e.out.e = e
	if sim.cfg.Faults.Crash && sim.restartAware && !run.Baseline {
		// Crash at one of the first tens to thousands of crash points, drawn
		// per seed; with probability 1/4 not at all, so that the steady
		// state is tested too.
		if !e.crash.chance(1, 4) {
			e.crashAt = 1 + e.crash.intn([]int{20, 200, 2000}[e.crash.intn(3)])
		}
	}
	return e
}

func (e *execution) moduleConfig() wazero.ModuleConfig {
	args := append([]string{"laplace.test"}, e.args...)
	return wazero.NewModuleConfig().
		WithName("").
		WithArgs(args...).
		WithEnv("PWD", e.sim.cfg.Dir).
		WithEnv("TMPDIR", "/tmp").
		WithEnv("HOME", "/tmp").
		WithEnv("LAPLACE", "1").
		WithStdout(&e.out).
		WithStderr(&e.out).
		WithRandSource(newRNG(e.seed, streamGuest+uint64(e.restartCount())*1000)).
		WithWalltime(e.clock.walltime, 1).
		WithNanotime(e.clock.nanotime, 1).
		WithNanosleep(e.clock.sleep).
		WithOsyield(e.clock.yield).
		WithFSConfig(e.fs.config())
}

func (e *execution) restartCount() int {
	if e.restarted {
		return int(e.fs.generation)
	}
	return 0
}

func (e *execution) restart() {
	e.crashed = false
	e.restarted = true
	e.crashAt = 0
	e.fs.crash()
	e.event("crash", "process crashed; restarting on the same disk")
}

// decide records a decision in the run's hash and, when tracing, as an event.
//
// The text is only formatted when tracing: decisions are made at every
// scheduling point, and formatting them took most of the host's time.
func (e *execution) decide(kind, format string, args ...any) {
	e.steps++
	e.hashDecision(kind, format, args)
	if e.sim.cfg.Trace {
		e.event(kind, fmt.Sprintf(format, args...))
	}
	e.crashPoint()
}

// hashDecision writes a decision to the run's hash in a form that identifies
// it as its formatted text would.
func (e *execution) hashDecision(kind, format string, args []any) {
	b := e.hashBuf[:0]
	b = append(b, kind...)
	b = append(b, 0)
	b = append(b, format...)
	for _, a := range args {
		b = append(b, 0)
		switch v := a.(type) {
		case uint64:
			b = binary.LittleEndian.AppendUint64(b, v)
		case []uint64:
			b = binary.LittleEndian.AppendUint64(b, uint64(len(v)))
			for _, x := range v {
				b = binary.LittleEndian.AppendUint64(b, x)
			}
		case string:
			b = append(b, v...)
		default:
			b = fmt.Append(b, v)
		}
	}
	b = append(b, '\n')
	e.hash.Write(b)
	e.hashBuf = b
}

// crashPoint is where the process may crash: every decision and every disk
// operation after setup.
func (e *execution) crashPoint() {
	if e.crashAt == 0 || !e.setupDone {
		return
	}
	e.points++
	if e.points >= e.crashAt {
		e.crashed = true
		e.countFault("crash")
		panic(errCrash)
	}
}

var errCrash = errors.New("laplace: injected crash")

func (e *execution) event(kind, text string) {
	if e.sim.cfg.Trace {
		e.events = append(e.events, Event{Time: e.clock.elapsed(), Kind: kind, Text: text})
	}
}

// where adds the source of the decision just traced to its event.
func (e *execution) where(fn, file string, line int) {
	if n := len(e.events); n > 0 {
		e.events[n-1].Text += fmt.Sprintf(" in %s (%s:%d)", fn, filepath.Base(file), line)
	}
}

func (e *execution) countFault(kind string) {
	e.faultCounts[kind]++
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	o.buf = append(o.buf, p...)
	o.mu.Unlock()
	if o.e.sim.cfg.Trace {
		o.e.events = append(o.e.events, Event{Time: o.e.clock.elapsed(), Kind: "output", Text: string(p)})
	}
	return len(p), nil
}

func (o *output) bytes() []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]byte(nil), o.buf...)
}

func readString(m api.Module, ptr, n uint32) string {
	b, ok := m.Memory().Read(ptr, n)
	if !ok {
		return ""
	}
	return string(b)
}

// stopping reports whether the run exceeded its time, and records that the
// guest was asked to stop.
func (e *execution) stopping() bool {
	if e.marked == nil && e.mark.Load() {
		e.marked = &progressMark{real: time.Now(), now: e.clock.now, steps: e.steps}
	}
	if !e.stopped && e.stop.Load() {
		e.stopped = true
		if m := e.marked; m != nil {
			e.progress = &Progress{
				Real:    time.Since(m.real),
				Virtual: time.Duration(e.clock.now - m.now),
				Steps:   e.steps - m.steps,
			}
		}
	}
	return e.stopped
}
