// Orchestrator: the flow of reading the command line and, for laplace test, building the tests
// with toolchain, running them in simulator with each seed and writing the results like go test.

// Package command implements the laplace command line.
package command

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kakkky/scope"
	"golang.org/x/sync/semaphore"

	"github.com/kakkky/laplace/internal/pkg/errs"
	"github.com/kakkky/laplace/internal/simulator"
	"github.com/kakkky/laplace/internal/toolchain"
)

const (
	exitSuccess      = 0
	exitFailure      = 1
	exitInvalidUsage = 2
)

// defaultRunTimeout is the real time one run may take without LAPLACE_RUNTIMEOUT. Each seed is a
// run of its own, so it is shorter than the default -timeout of go test (10 minutes).
const defaultRunTimeout = 2 * time.Minute

var (
	ErrInvalidUsage = errs.New("invalid usage")
	// ErrTestsFailed reports that tests failed. The failures have already been
	// printed, so it is not printed again.
	ErrTestsFailed = errs.New("tests failed")
)

//go:embed docs/usage.txt
var usageText string

// The trailing newline is trimmed so that usage can be embedded in error
// messages, which the caller terminates with its own newline.
var usage = strings.TrimSuffix(usageText, "\n")

//go:embed docs/test.txt
var testUsageText string

var testUsage = strings.TrimSuffix(testUsageText, "\n")

// --- Run ---

// Run runs the laplace command with args (without the program name) and
// returns the exit code. Errors are reported to stderr.
func Run(args []string, stdout, stderr io.Writer) (exitCode int) {
	err := run(args, userCacheDir(), stdout)
	switch {
	case err == nil:
		return exitSuccess
	case errors.Is(err, ErrTestsFailed):
		return exitFailure
	case errors.Is(err, ErrInvalidUsage):
		fmt.Fprintf(stderr, "laplace: %v\n", err)
		return exitInvalidUsage
	default:
		fmt.Fprintf(stderr, "laplace: %v\n", err)
		return exitFailure
	}
}

// run runs the subcommand in args. cacheDir is the directory that holds the patched Go and the
// compiled test binaries, which are reused from then on.
func run(args []string, cacheDir string, stdout io.Writer) error {
	if len(args) == 0 {
		return ErrInvalidUsage.With("no command given\n\n" + usage)
	}
	switch args[0] {
	case "test":
		return runTest(args[1:], ".", cacheDir, stdout)
	case "version":
		return runVersion(cacheDir, stdout)
	case "help", "-h", "-help", "--help":
		return runHelp(stdout, args[1:])
	}
	return ErrInvalidUsage.With(fmt.Sprintf("unknown command %q\n\n%s", args[0], usage))
}

func runVersion(cacheDir string, w io.Writer) error {
	laplaceVersion := "(devel)"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		laplaceVersion = bi.Main.Version
	}
	fmt.Fprintf(w, "laplace %s\n", laplaceVersion)

	tc, err := toolchain.New(".", cacheDir)
	if err != nil {
		return err
	}
	if err := tc.CheckGoVersion(); err != nil {
		fmt.Fprintf(w, "go: %s (not supported)\n%v\n", tc.GoVersion(), err)
		return nil
	}
	fmt.Fprintf(w, "go: %s (supported)\n", tc.GoVersion())
	return nil
}

func runHelp(w io.Writer, args []string) error {
	var topic string
	if len(args) > 0 {
		topic = args[0]
	}
	switch topic {
	case "test":
		fmt.Fprintln(w, testUsage)
	default:
		fmt.Fprintln(w, usage)
	}
	return nil
}

// --- laplace test ---

// errFailFast cancels, with -failfast, the other test functions and the seeds of the package.
var errFailFast = errors.New("failfast")

// packageTestResult is the output that concurrently running packages wrote, and whether they all
// passed. The receiver writes it out in order.
type packageTestResult struct {
	output []byte
	passed bool
}

// testFuncResult is the output that concurrently running test functions wrote, and whether each
// passed. The receiver writes it out in order.
type testFuncResult struct {
	output []byte
	passed bool
}

// runTest runs the tests of the packages that args name, relative to workDir,
// on the simulator.
func runTest(args []string, workDir, cacheDir string, w io.Writer) error {
	testOpts, patterns, err := newTestArgsParser().parse(args)
	if err != nil {
		return err
	}
	testOpts.checkDeterminism = os.Getenv("LAPLACE_CHECK_DETERMINISM") == "1"
	testOpts.runTimeout = defaultRunTimeout
	if v := os.Getenv("LAPLACE_RUNTIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return ErrInvalidUsage.With(fmt.Sprintf("LAPLACE_RUNTIMEOUT=%s is not a positive duration", v))
		}
		testOpts.runTimeout = d
	}
	tc, err := toolchain.New(workDir, cacheDir)
	if err != nil {
		return err
	}
	if err := tc.CheckGoVersion(); err != nil {
		return err
	}
	pkgs, err := tc.ListPackages(patterns)
	if err != nil {
		return err
	}
	// The seed runs running at the same time, across packages and test functions, are capped at
	// -parallel. The runs that only list the tests do not count: each runs once per package and
	// finishes quickly.
	sem := semaphore.NewWeighted(int64(testOpts.parallel))
	var failed bool
	// Building a package is CPU bound, so packages build and run up to as many at a time as go
	// test builds (GOMAXPROCS).
	err = scope.Run(context.Background(), func(s *scope.Scope) error {
		results := make([]scope.Future[packageTestResult], len(pkgs))
		for i, pkg := range pkgs {
			results[i] = s.GoFuture(func(ctx context.Context) (packageTestResult, error) {
				var b bytes.Buffer
				passed := handleTestPackage(ctx, tc, sem, pkg, testOpts, cacheDir, &b)
				return packageTestResult{output: b.Bytes(), passed: passed}, nil
			})
		}
		// As go test, the packages are written in their order, each as soon as it and the ones
		// before it are done.
		for _, f := range results {
			res, _ := f.Wait()
			w.Write(res.output)
			failed = failed || !res.passed
		}
		return nil
	}, scope.WithMaxConcurrency(runtime.GOMAXPROCS(0)))
	if err != nil {
		return err
	}
	// Like go test, a final FAIL line reports that some package failed.
	if failed {
		fmt.Fprintln(w, "FAIL")
		return ErrTestsFailed
	}
	return nil
}

// handleTestPackage builds the tests of pkg and loads them into a simulator,
// then writes to w, as go test does, the list of the tests with -list or the
// results of running them otherwise. It reports whether everything passed.
func handleTestPackage(ctx context.Context, tc *toolchain.Toolchain, sem *semaphore.Weighted, pkg toolchain.Package, testOpts testOptions, cacheDir string, w io.Writer) bool {
	start := time.Now()
	wasm, err := tc.BuildPackageTest(pkg.ImportPath, toolchain.BuildOptions{Preempt: testOpts.preempt.value})
	if err != nil {
		// A package that cannot build because of code that wasip1 lacks is
		// skipped rather than failed.
		if reason := wasip1SkipReason(tc, pkg); reason != "" {
			fmt.Fprintf(w, "skip\t%s\t%s\n", pkg.ImportPath, reason)
			return true
		}
		fmt.Fprintln(w, err)
		switch {
		case errors.Is(err, toolchain.ErrSetupFailed):
			return packageTestFailed(w, pkg, time.Time{}, " [setup failed]")
		case errors.Is(err, toolchain.ErrBuildFailed):
			return packageTestFailed(w, pkg, time.Time{}, " [build failed]")
		default:
			// The build was never attempted, for example because the go command
			// could not start. The tests cannot run, so the package fails.
			return packageTestFailed(w, pkg, time.Time{}, " [build failed]")
		}
	}
	if wasm == nil {
		fmt.Fprintf(w, "?   \t%s\t[no test files]\n", pkg.ImportPath)
		return true
	}
	sim, err := simulator.New(ctx, wasm, simulator.Config{CacheDir: cacheDir, WorkDir: pkg.Dir, RunTimeout: testOpts.runTimeout})
	if err != nil {
		fmt.Fprintln(w, err)
		return packageTestFailed(w, pkg, time.Time{}, " [setup failed]")
	}
	defer sim.Close(ctx)

	switch {
	case testOpts.list != "":
		return listPackageTest(ctx, sim, pkg, testOpts, start, w)
	default:
		return runPackageTest(ctx, sim, sem, pkg, testOpts, start, w)
	}
}

// wasip1SkipReason returns why the tests of pkg cannot run on wasip1, or "" if
// they can or the reason is unknown.
func wasip1SkipReason(tc *toolchain.Toolchain, pkg toolchain.Package) string {
	incompatibles, err := tc.Wasip1IncompatiblePackages(pkg.ImportPath)
	if err != nil || len(incompatibles) == 0 {
		return ""
	}
	b := incompatibles[0]
	reason := fmt.Sprintf("%s has files not built for wasip1 (%s)", b.ImportPath, strings.Join(b.OtherFiles, ", "))
	if len(b.CgoFiles) > 0 {
		reason = b.ImportPath + " uses cgo"
	}
	if len(incompatibles) > 1 {
		reason += fmt.Sprintf(" (and %d more packages)", len(incompatibles)-1)
	}
	return "does not build for wasip1: " + reason
}

// listPackageTest writes to w the names of the tests that match -list, as go
// test does.
func listPackageTest(ctx context.Context, sim *simulator.Simulator, pkg toolchain.Package, testOpts testOptions, start time.Time, w io.Writer) bool {
	res, err := sim.Run(ctx, simulator.RunOptions{ListPattern: testOpts.list})
	w.Write(res.Output)
	switch {
	case err != nil:
		fmt.Fprintf(w, "laplace: listing tests stopped without an exit code: %v\n", err)
		return packageTestFailed(w, pkg, start, "")
	case res.Status != simulator.StatusPassed:
		return packageTestFailed(w, pkg, start, "")
	default:
		return packageTestPassed(w, pkg, start, "")
	}
}

// runPackageTest runs all the tests that match -run concurrently and writes the results to w in
// the order of the source, as go test. With -failfast, one failure starts no new test. It reports
// whether they all passed.
func runPackageTest(ctx context.Context, sim *simulator.Simulator, sem *semaphore.Weighted, pkg toolchain.Package, testOpts testOptions, start time.Time, w io.Writer) bool {
	tests, err := listTestFuncs(ctx, sim, testOpts.run)
	switch {
	case err != nil:
		fmt.Fprintln(w, err)
		return packageTestFailed(w, pkg, start, "")
	case len(tests) == 0:
		if testOpts.verbose {
			// go test -v shows these two lines, which the test binary prints.
			fmt.Fprintln(w, "testing: warning: no tests to run\nPASS")
		}
		return packageTestPassed(w, pkg, start, " [no tests to run]")
	}

	corpus := newTestFuncCorpus(pkg.Dir)
	passed := true
	scope.Run(ctx, func(s *scope.Scope) error {
		results := make([]scope.Future[testFuncResult], len(tests))
		for i, test := range tests {
			results[i] = s.GoFuture(func(ctx context.Context) (testFuncResult, error) {
				var b bytes.Buffer
				res := testFuncResult{passed: runTestFunc(ctx, sim, sem, corpus, pkg, test, testOpts, &b)}
				res.output = b.Bytes()
				if !res.passed && testOpts.failfast {
					return res, errFailFast
				}
				return res, nil
			})
		}
		// A test cancelled by -failfast runs no seed and ends up as passed with empty output.
		// Some other test has failed then, so the package as a whole stays failed.
		for _, f := range results {
			res, _ := f.Wait()
			w.Write(res.output)
			passed = passed && res.passed
		}
		return nil
	})

	switch {
	case !passed:
		fmt.Fprintln(w, "FAIL")
		return packageTestFailed(w, pkg, start, "")
	case testOpts.verbose:
		fmt.Fprintln(w, "PASS")
		return packageTestPassed(w, pkg, start, "")
	default:
		return packageTestPassed(w, pkg, start, "")
	}
}

// listTestFuncs has the test binary print the list of tests, and returns the top-level tests in
// it that match run, in source order.
func listTestFuncs(ctx context.Context, sim *simulator.Simulator, run string) ([]testFunc, error) {
	res, err := sim.Run(ctx, simulator.RunOptions{ListPattern: "."})
	if err != nil {
		return nil, fmt.Errorf("listing tests: %w\n%s", err, res.Output)
	}
	if res.Status != simulator.StatusPassed {
		return nil, fmt.Errorf("listing tests:\n%s", res.Output)
	}
	return newTestFuncMatcher().match(run, res.Output)
}

// runTestFunc runs the test function test with the seeds of the corpus and then with each seed of
// testOpts, -parallel at a time, and writes the result to w like go test. With -failfast, one
// failure starts no new seed. The first seed that fails is kept in the corpus. It reports whether
// all the seeds passed.
func runTestFunc(ctx context.Context, sim *simulator.Simulator, sem *semaphore.Weighted, corpus *testFuncCorpus, pkg toolchain.Package, test testFunc, testOpts testOptions, w io.Writer) bool {
	freshSeeds, corpusSeeds, err := seedsToRun(corpus, test, testOpts)
	if err != nil {
		fmt.Fprintf(w, "laplace: %s: %v\n", test.name, err)
		return false
	}
	// The seeds of the corpus run first, to check the failures found before.
	seeds := slices.Concat(corpusSeeds, freshSeeds)

	runSeed := func(ctx context.Context, seed uint64) (simulator.Result, error) {
		return sim.Run(ctx, simulator.RunOptions{Seed: seed, RunPattern: test.runPattern, Verbose: testOpts.verbose})
	}
	recorder := runSeeds(ctx, sem, seeds, len(corpusSeeds), runSeed, testOpts)

	// A seed that does not replay the same would not fail the same way from the corpus.
	if recorder.failedCount > 0 && recorder.nondeterministicCount == 0 {
		path, err := corpus.save(test.name, recorder.firstFailedSeed, testOpts)
		if err != nil {
			fmt.Fprintf(w, "laplace: %s: saving seed %d in the corpus: %v\n", test.name, recorder.firstFailedSeed, err)
		}
		recorder.failedCorpusPath = path
	}
	w.Write(recorder.format(pkg.ImportPath, test, testOpts))
	return recorder.passed()
}

// runSeeds runs the seeds in the order of seeds and records their outcome in a testFuncRecorder,
// which it returns. At most -parallel of them run at the same time (sem). The seeds start in their
// order, so with -failfast the first seed that fails is the first one in the order. With
// checkDeterminism, every seed is run again to check that the seed decides the run.
func runSeeds(ctx context.Context, sem *semaphore.Weighted, seeds []uint64, corpusCount int, runSeed func(context.Context, uint64) (simulator.Result, error), testOpts testOptions) *testFuncRecorder {
	// isDeterministic runs the seed again and reports whether the run gives the same res and err.
	// If not, something the seed does not decide got in.
	isDeterministic := func(ctx context.Context, seed uint64, res simulator.Result, err error) bool {
		// Where a run stopped at the time limit stops depends on real time, so running it again
		// does not give the same run.
		if res.Status == simulator.StatusStopped {
			return true
		}
		replayRes, replayErr := runSeed(ctx, seed)
		return (replayErr != nil) == (err != nil) && replayRes.Status == res.Status && replayRes.Fingerprint == res.Fingerprint
	}

	// runOutcome is how the run of one seed went. The seed and its outcome are in one value.
	// Each worker writes only the slot of its own seed, so recording needs no lock. A seed
	// cancelled by -failfast leaves its slot with ran unset.
	type runOutcome struct {
		ran           bool
		seed          uint64
		res           simulator.Result
		err           error
		deterministic bool
	}
	outcomes := make([]runOutcome, len(seeds))
	var (
		mu          sync.Mutex
		nextSeedIdx int
	)
	// -parallel workers keep taking the next seed until all of them have run. The seeds start in
	// their order, so with -failfast the first seed that fails is the first one in the order. The
	// goroutines also stay at this number, however large -count is.
	scope.Run(ctx, func(s *scope.Scope) error {
		for range min(testOpts.parallel, len(seeds)) {
			s.Go(func(ctx context.Context) error {
				for {
					mu.Lock()
					seedIdx := nextSeedIdx
					nextSeedIdx++
					mu.Unlock()
					if seedIdx >= len(seeds) {
						// Every seed has been taken by another worker, so this worker has no work left.
						return nil
					}
					if err := sem.Acquire(ctx, 1); err != nil {
						return nil // cancelled by -failfast
					}
					res, err := runSeed(ctx, seeds[seedIdx])
					// With checkDeterminism, every seed is run again to check that the seed decides
					// the run.
					deterministic := true
					if testOpts.checkDeterminism {
						deterministic = isDeterministic(ctx, seeds[seedIdx], res, err)
					}
					sem.Release(1)
					outcomes[seedIdx] = runOutcome{ran: true, seed: seeds[seedIdx], res: res, err: err, deterministic: deterministic}
					if (err != nil || res.Status != simulator.StatusPassed) && testOpts.failfast {
						return errFailFast
					}
				}
			})
		}
		return nil
	})

	// The slots are in the order of the seeds, so recording them from the head records them in
	// order. That is where the first seed that fails becomes known.
	recorder := newTestFuncRecorder()
	recorder.corpusCount = corpusCount
	for _, o := range outcomes {
		if !o.ran {
			continue
		}
		recorder.record(o.seed, o.res, o.err)
		if !o.deterministic {
			recorder.recordNondeterministic(o.seed)
		}
	}

	// The first seed that failed is run again, and a failure that does not reproduce is reported
	// as such. It runs even when -failfast has cancelled ctx, with a ctx that is not cancelled.
	if recorder.failedCount > 0 && !testOpts.checkDeterminism {
		ctx := context.WithoutCancel(ctx)
		// Running the seed again is a seed run too, so it waits for a slot of sem. The ctx is not
		// cancelled, so this always succeeds.
		_ = sem.Acquire(ctx, 1)
		if !isDeterministic(ctx, recorder.firstFailedSeed, recorder.firstFailedRes, recorder.firstFailedErr) {
			recorder.recordNondeterministic(recorder.firstFailedSeed)
		}
		sem.Release(1)
	}
	return recorder
}

// seedsToRun returns the seeds to run test with: the fresh seeds, -count seeds to try this time,
// and the seeds of the corpus, which failed before. With -seed, there are only fresh seeds
// counting up from it, to replay it. Otherwise, the fresh seeds count up from a random one, and
// there are the seeds of the corpus kept with the flags of testOpts.
func seedsToRun(corpus *testFuncCorpus, test testFunc, testOpts testOptions) (freshSeeds, corpusSeeds []uint64, err error) {
	// A random base seed is kept short enough to type in a reproduce command.
	base := rand.Uint64N(1_000_000_000)
	switch {
	case testOpts.seed != nil:
		base = *testOpts.seed
	default:
		if corpusSeeds, err = corpus.seeds(test.name, testOpts); err != nil {
			return nil, nil, err
		}
	}
	for i := range testOpts.count {
		freshSeeds = append(freshSeeds, base+uint64(i))
	}
	return freshSeeds, corpusSeeds, nil
}

// packageTestPassed writes the ok line of pkg and returns true. The elapsed
// time is omitted if start is zero; note ends the line.
func packageTestPassed(w io.Writer, pkg toolchain.Package, start time.Time, note string) bool {
	fmt.Fprintf(w, "ok  \t%s%s%s\n", pkg.ImportPath, elapsed(start), note)
	return true
}

// packageTestFailed writes the FAIL line of pkg and returns false. The
// elapsed time is omitted if start is zero; note ends the line.
func packageTestFailed(w io.Writer, pkg toolchain.Package, start time.Time, note string) bool {
	fmt.Fprintf(w, "FAIL\t%s%s%s\n", pkg.ImportPath, elapsed(start), note)
	return false
}

// elapsed returns the time since start as "\t1.234s", or "" if start is zero.
func elapsed(start time.Time) string {
	if start.IsZero() {
		return ""
	}
	return fmt.Sprintf("\t%.3fs", time.Since(start).Seconds())
}

// userCacheDir returns the directory for what laplace makes. If there is no user cache directory
// (for example, when $HOME is not set), it uses a directory in the temporary directory and reuses
// it there.
func userCacheDir() string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "laplace")
}
