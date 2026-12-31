// Orchestrator: the flow of reading the command line and, for laplace test, building the tests
// with toolchain, running them in simulator with each seed and writing the results like go test.

// Package command implements the laplace command line.
package command

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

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
	ctx := context.Background()
	var failed bool
	for _, pkg := range pkgs {
		if !handleTestPackage(ctx, tc, pkg, testOpts, cacheDir, w) {
			failed = true
		}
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
func handleTestPackage(ctx context.Context, tc *toolchain.Toolchain, pkg toolchain.Package, testOpts testOptions, cacheDir string, w io.Writer) bool {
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
		return runPackageTest(ctx, sim, pkg, testOpts, start, w)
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

// runPackageTest runs the tests that match -run one at a time and writes the
// results to w as go test does. It reports whether they all passed.
func runPackageTest(ctx context.Context, sim *simulator.Simulator, pkg toolchain.Package, testOpts testOptions, start time.Time, w io.Writer) bool {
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
	for _, test := range tests {
		if !runTestFunc(ctx, sim, corpus, pkg, test, testOpts, w) {
			passed = false
		}
	}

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

// runTestFunc runs the test function test with the seeds of its corpus entries and then with
// each seed of testOpts, and writes the result to w like go test. The first seed that fails is
// kept in the corpus. It reports whether all the seeds passed.
func runTestFunc(ctx context.Context, sim *simulator.Simulator, corpus *testFuncCorpus, pkg toolchain.Package, test testFunc, testOpts testOptions, w io.Writer) bool {
	freshSeeds, corpusSeeds, err := seedsToRun(corpus, test, testOpts)
	if err != nil {
		fmt.Fprintf(w, "laplace: %s: %v\n", test.name, err)
		return false
	}
	// The seeds of the corpus run first, to check the failures found before.
	seeds := slices.Concat(corpusSeeds, freshSeeds)

	opts := simulator.RunOptions{RunPattern: test.runPattern, Verbose: testOpts.verbose}
	result := newTestFuncResult()
	result.corpusCount = len(corpusSeeds)
	for i, seed := range seeds {
		opts.Seed = seed
		res, err := sim.Run(ctx, opts)
		if i == 0 {
			result.firstOutput = res.Output
		}
		result.runCount++
		// replay is whether to run this seed again. With checkDeterminism every seed is replayed,
		// otherwise only the first seed that failed.
		replay := testOpts.checkDeterminism
		if err != nil || res.Status != simulator.StatusPassed {
			result.failedCount++
			if result.failedCount == 1 {
				result.failedSeed, result.failedRes, result.failedErr = seed, res, err
				replay = true
			}
		}
		// Where a run stopped at the time limit stops depends on real time, so running it again
		// does not give the same run.
		if res.Status == simulator.StatusStopped {
			replay = false
		}
		// Run the seed again: a different run means that something the seed does not decide got in.
		if replay {
			replayRes, replayErr := sim.Run(ctx, opts)
			if (replayErr != nil) != (err != nil) || replayRes.Status != res.Status || replayRes.Fingerprint != res.Fingerprint {
				result.nondeterministicCount++
				if result.nondeterministicCount == 1 {
					result.nondeterministicSeed = seed
				}
			}
		}
	}

	// A seed that does not replay the same would not fail the same way from the corpus.
	if result.failedCount > 0 && result.nondeterministicCount == 0 {
		path, err := corpus.save(test.name, result.failedSeed, testOpts)
		if err != nil {
			fmt.Fprintf(w, "laplace: %s: saving seed %d in the corpus: %v\n", test.name, result.failedSeed, err)
		}
		result.failedCorpusPath = path
	}
	w.Write(result.format(pkg.ImportPath, test, testOpts))
	return result.passed()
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
