package command

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kakkky/laplace/internal/simulator"
	"github.com/kakkky/laplace/internal/toolchain"
	"github.com/kakkky/scope"
)

// tester runs one laplace test: packages, then the tests of each, then the
// seeds of each test, all at the same time.
type tester struct {
	tc     *toolchain.Toolchain
	f      testFlags
	slots  slots
	status *status
}

// slots bound the runs of the simulator that execute at the same time,
// across all packages and tests, to -parallel.
type slots chan struct{}

// packageResult is the outcome of one package, with its output to report in
// order.
type packageResult struct {
	out []byte
	ok  bool
}

// testResult is the outcome of one test over its seeds, with its output to
// report in order.
type testResult struct {
	runs, failed int
	failure      *simulator.Result // the failing run with the lowest seed index
	failIdx      int
	faults       map[string]int
	asserts      map[string]*simulator.Assert
	out          []byte
	ok           bool
}

// runTimeout bounds the real time of a single run. Virtual time is
// controlled by the test's own -timeout. LAPLACE_RUNTIMEOUT shortens it for
// laplace's own end-to-end tests.
var runTimeout = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("LAPLACE_RUNTIMEOUT")); err == nil && d > 0 {
		return d
	}
	return 2 * time.Minute
}()

// errFailFast cancels the other tests and seeds under -failfast.
var errFailFast = errors.New("failfast")

var testName = regexp.MustCompile(`^(Test|Example|Fuzz)\w*$`)

func runTest(args []string, stdout, stderr io.Writer) int {
	f, err := parseTestFlags(args)
	if err != nil {
		fmt.Fprintf(stderr, "laplace test: %v\nRun \"laplace help test\" for usage.\n", err)
		return 2
	}
	tc, err := toolchain.New()
	if err == nil {
		err = tc.CheckSupported()
	}
	if err != nil {
		fmt.Fprintln(stderr, "laplace:", err)
		return 2
	}
	pkgs, err := tc.ListPackages(f.packages, f.tags)
	if err != nil {
		fmt.Fprintln(stderr, "laplace:", err)
		return 2
	}
	t := &tester{tc: tc, f: f, slots: make(slots, f.parallel), status: newStatus(stderr, f.json)}
	ok := t.run(context.Background(), pkgs, stdout)
	t.status.close()
	if !ok {
		return 1
	}
	return 0
}

// run tests pkgs and writes their output to w in order. Packages are built
// and explored at the same time, as go test does.
func (t *tester) run(ctx context.Context, pkgs []toolchain.Package, w io.Writer) bool {
	ok := true
	scope.Run(ctx, func(s *scope.Scope) error {
		results := make([]scope.Future[packageResult], len(pkgs))
		for i, p := range pkgs {
			results[i] = s.GoFuture(func(ctx context.Context) (packageResult, error) {
				return t.testPackage(ctx, p), nil
			})
		}
		for _, r := range results {
			res, _ := r.Wait()
			t.status.write(w, res.out)
			ok = ok && res.ok
		}
		return nil
	}, scope.WithMaxConcurrency(runtime.GOMAXPROCS(0)))
	return ok
}

// testPackage tests every test function of a package that matches -run, all
// at the same time. Each test runs alone (-test.run=^Name$) under each seed,
// so a seed of one test replays exactly with that -run, whatever the other
// tests do.
func (t *tester) testPackage(ctx context.Context, p toolchain.Package) packageResult {
	var buf bytes.Buffer
	rep := &reporter{w: &buf, json: t.f.json}
	done := func(ok bool) packageResult { return packageResult{out: buf.Bytes(), ok: ok} }
	start := time.Now()
	rep.start(p.ImportPath)
	if p.Error != nil {
		rep.pkgFail(p.ImportPath, p.Error.Err, time.Since(start))
		return done(false)
	}
	if len(p.TestGoFiles)+len(p.XTestGoFiles) == 0 {
		rep.noTests(p.ImportPath)
		return done(true)
	}

	sim, cleanup, err := t.newSimulator(ctx, p, t.f, t.f.replaying() && t.f.verbose)
	if err != nil {
		return done(rep.buildError(p.ImportPath, err, time.Since(start)))
	}
	defer cleanup()
	if t.f.list != "" {
		res := sim.Run(ctx, simulator.Run{Args: []string{"-test.list=" + t.f.list}, Baseline: true})
		if res.Failed() {
			rep.pkgFail(p.ImportPath, string(res.Output), time.Since(start))
			return done(false)
		}
		rep.listed(p.ImportPath, res.Output, time.Since(start))
		return done(true)
	}
	tests, err := listTests(ctx, sim, t.f)
	if err != nil {
		rep.pkgFail(p.ImportPath, err.Error(), time.Since(start))
		return done(false)
	}

	results := make([]scope.Future[testResult], len(tests))
	scope.Run(ctx, func(s *scope.Scope) error {
		for i, test := range tests {
			results[i] = s.GoFuture(func(ctx context.Context) (testResult, error) {
				r := t.testOne(ctx, sim, p, test)
				if !r.ok && t.f.failfast {
					return r, errFailFast
				}
				return r, nil
			})
		}
		return nil
	})

	ok := true
	var runs, failed int
	faults := map[string]int{}
	for _, r := range results {
		res, _ := r.Wait()
		buf.Write(res.out)
		ok = ok && res.ok
		runs += res.runs
		failed += res.failed
		for k, v := range res.faults {
			faults[k] += v
		}
	}
	switch {
	case !ok && t.f.replaying():
		rep.pkgFail(p.ImportPath, "", time.Since(start))
	case !ok:
		rep.pkgFailSummary(p.ImportPath, len(tests), runs, failed, faults, time.Since(start))
	default:
		rep.pkgOK(p.ImportPath, len(tests), runs, faults, time.Since(start))
	}
	return done(ok)
}

// testOne replays the saved seeds of test, then replays -seed or -schedule or
// explores, and returns what to report.
func (t *tester) testOne(ctx context.Context, sim *simulator.Simulator, p toolchain.Package, test string) testResult {
	var buf bytes.Buffer
	rep := &reporter{w: &buf, json: t.f.json}
	ok := true
	var savedRuns, savedFailed int
	// -seed and -schedule replay only what they name.
	for _, sv := range loadSaved(p.Dir) {
		if sv.test != test || t.f.replaying() {
			continue
		}
		savedRuns++
		res, err := t.runOne(ctx, p, sv.flags, test, sv.seed)
		if err != nil {
			rep.printf(p.ImportPath, test, "--- FAIL: %s: replaying %s: %v\n", test, sv.path, err)
			ok = false
			savedFailed++
			continue
		}
		if res.Failed() {
			ok = false
			savedFailed++
			rep.failure(p, sv.flags, test, res, sv.path, false, false, true)
		}
	}

	var r *testResult
	switch {
	case t.f.replaying():
		r = newTestResult()
		res, err := t.replay(ctx, sim, t.f, test, t.f.replayed())
		if err != nil && res == nil {
			rep.printf(p.ImportPath, test, "--- FAIL: %s: %v\n", test, err)
			ok = false
			break
		}
		rep.replay(p, t.f, test, res)
		r.runs++
		ok = ok && !res.Failed()
	default:
		if t.f.exhaustive {
			r = t.exploreExhaustive(ctx, sim, p, test, rep)
		} else {
			r = t.explore(ctx, sim, p, test, rep)
		}
		if fail := r.failure; fail != nil {
			ok = false
			saved := saveSeed(p.Dir, test, fail.Seed, t.f.savedFlags())
			// A hung run is cut off at a point of real time, so its replay
			// would take as long and could end elsewhere.
			deterministic, miscompiled := true, false
			if !fail.Hung {
				again, err := t.replay(ctx, sim, t.f, test, fail.Seed)
				deterministic = err == nil && again.Hash == fail.Hash && again.ExitCode == fail.ExitCode
				miscompiled = deterministic && t.interpretedDiffers(ctx, sim, test, fail)
			}
			rep.failure(p, t.f, test, fail, saved, !deterministic, miscompiled, true)
		}
		for _, a := range r.unmetAsserts() {
			ok = false
			rep.unmetAssert(p.ImportPath, test, a, r.runs)
		}
	}
	r.runs += savedRuns
	r.failed += savedFailed
	r.ok, r.out = ok, buf.Bytes()
	return *r
}

// interpretedDiffers replays a failing run on wazero's interpreter and reports
// whether it ends otherwise there, which points at wazero's compiler rather
// than at the code under test.
func (t *tester) interpretedDiffers(ctx context.Context, sim *simulator.Simulator, test string, fail *simulator.Result) bool {
	isim, err := sim.Interpreted(ctx)
	if err != nil {
		return false
	}
	res, err := t.replay(ctx, isim, t.f, test, fail.Seed)
	return err == nil && !res.Hung && (res.Hash != fail.Hash || res.ExitCode != fail.ExitCode)
}

// runOne builds the package with f and runs test under seed.
func (t *tester) runOne(ctx context.Context, p toolchain.Package, f testFlags, test string, seed uint64) (*simulator.Result, error) {
	sim, cleanup, err := t.newSimulator(ctx, p, f, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return t.replay(ctx, sim, f, test, seed)
}

// newSimulator builds the tests of p with f for the simulation and loads
// them. f is not always t.f: saved seeds carry their own flags.
func (t *tester) newSimulator(ctx context.Context, p toolchain.Package, f testFlags, trace bool) (*simulator.Simulator, func(), error) {
	tmp, err := os.MkdirTemp("", "laplace-build-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { os.RemoveAll(tmp) }
	wasm, err := t.tc.BuildTestBinary(toolchain.TestBuild{
		ImportPath: p.ImportPath,
		OutDir:     tmp,
		Tags:       f.tags,
		Preempt:    f.buildPreempt(),
		Race:       f.race,
		Disk:       f.faults.Disk,
	})
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	bin, err := os.ReadFile(wasm)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	sim, err := simulator.New(ctx, bin, simulator.Config{
		Strategy: f.strategy,
		PCTDepth: f.pctdepth,
		Preempt:  f.simPreempt(),
		Faults:   f.faults,
		Dir:      p.Dir,
		Timeout:  runTimeout,
		Trace:    trace,
		CacheDir: t.tc.CacheDir(),
	})
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return sim, func() { sim.Close(ctx); cleanup() }, nil
}

// listTests returns the tests, examples and fuzz targets (whose seed corpus
// go test runs) that match -run, in source order.
func listTests(ctx context.Context, sim *simulator.Simulator, f testFlags) ([]string, error) {
	res := sim.Run(ctx, simulator.Run{Args: []string{"-test.list=" + f.runPattern()}, Baseline: true})
	if res.Failed() {
		return nil, fmt.Errorf("listing tests: %s", res.Output)
	}
	var tests []string
	for _, line := range strings.Split(string(res.Output), "\n") {
		if testName.MatchString(line) {
			tests = append(tests, line)
		}
	}
	return tests, nil
}

// runSeed runs the test selected by args under seed, in a slot.
func (t *tester) runSeed(ctx context.Context, sim *simulator.Simulator, args []string, seed uint64) *simulator.Result {
	var res *simulator.Result
	t.slots.do(ctx, func() { res = sim.Run(ctx, simulator.Run{Seed: seed, Args: args}) })
	if res == nil {
		return &simulator.Result{Seed: seed, Err: ctx.Err()}
	}
	t.status.ran(res.Failed())
	return res
}

// replay runs test under n, a seed or with -exhaustive the index of a
// schedule. f is not always t.f: saved seeds carry their own flags.
func (t *tester) replay(ctx context.Context, sim *simulator.Simulator, f testFlags, test string, n uint64) (*simulator.Result, error) {
	var res *simulator.Result
	args := f.argsFor(test)
	if f.exhaustive {
		t.slots.do(ctx, func() { res = sim.Schedule(ctx, args, n) })
		if res == nil {
			return nil, ctx.Err()
		}
	} else {
		res = t.runSeed(ctx, sim, args, n)
	}
	return res, res.Err
}

// explore runs -count seeds starting from a random one, -parallel at a time.
func (t *tester) explore(ctx context.Context, sim *simulator.Simulator, p toolchain.Package, test string, rep *reporter) *testResult {
	r := newTestResult()
	args := t.f.argsFor(test)
	base := randomSeed()
	var (
		mu   sync.Mutex
		next int
	)
	// -parallel workers take the next seed until -count are run, so that a
	// large -count does not start as many goroutines.
	scope.Run(ctx, func(s *scope.Scope) error {
		for range min(t.f.parallel, t.f.count) {
			s.Go(func(ctx context.Context) error {
				for {
					mu.Lock()
					i := next
					next++
					mu.Unlock()
					if i >= t.f.count {
						return nil
					}
					res := t.runSeed(ctx, sim, args, base+uint64(i))
					if ctx.Err() != nil {
						return nil // cancelled by -failfast; the run did not finish
					}
					mu.Lock()
					failed := r.add(i, res)
					rep.progress(p.ImportPath, test, t.f, res)
					mu.Unlock()
					if failed && t.f.failfast {
						return errFailFast
					}
				}
			})
		}
		return nil
	})
	return r
}

// exploreExhaustive enumerates schedules in order, at most -count of them.
// The seed of each result is the schedule's index.
func (t *tester) exploreExhaustive(ctx context.Context, sim *simulator.Simulator, p toolchain.Package, test string, rep *reporter) *testResult {
	r := newTestResult()
	var complete bool
	// The schedules run one after the other, so the search takes one slot.
	t.slots.do(ctx, func() {
		complete = sim.Exhaustive(ctx, t.f.argsFor(test), t.f.count, func(res *simulator.Result) bool {
			failed := r.add(int(res.Seed), res)
			rep.progress(p.ImportPath, test, t.f, res)
			return !(failed && t.f.failfast)
		})
	})
	rep.exhaustive(p.ImportPath, test, r.runs, complete)
	return r
}

// do runs fn in a slot, waiting for one to be free; it does not run fn if ctx
// is cancelled first.
func (sl slots) do(ctx context.Context, fn func()) {
	select {
	case sl <- struct{}{}:
		defer func() { <-sl }()
		fn()
	case <-ctx.Done():
	}
}

func newTestResult() *testResult {
	return &testResult{faults: map[string]int{}, asserts: map[string]*simulator.Assert{}}
}

// add records the result of the i-th run and reports whether it failed.
func (r *testResult) add(i int, res *simulator.Result) bool {
	r.runs++
	for k, v := range res.Faults {
		r.faults[k] += v
	}
	for k, a := range res.Asserts {
		t, ok := r.asserts[k]
		if !ok {
			t = &simulator.Assert{Kind: a.Kind, Message: a.Message}
			r.asserts[k] = t
		}
		t.Hits += a.Hits
		t.Trues += a.Trues
	}
	if !res.Failed() {
		return false
	}
	r.failed++
	if r.failure == nil || i < r.failIdx {
		r.failIdx, r.failure = i, res
	}
	return true
}

// unmetAsserts returns Sometimes and Reachable assertions that never held.
func (r *testResult) unmetAsserts() []*simulator.Assert {
	var out []*simulator.Assert
	for _, a := range r.asserts {
		if a.Trues == 0 {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Message < out[j].Message })
	return out
}

func randomSeed() uint64 {
	var b [8]byte
	rand.Read(b[:])
	// Keep seeds small enough to read and type comfortably.
	return binary.LittleEndian.Uint64(b[:]) % 1_000_000_000
}
