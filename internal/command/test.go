package command

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kakkky/laplace/internal/simulator"
	"github.com/kakkky/laplace/internal/toolchain"
)

// --- Entry point and flags ---

// testFlags are the flags of laplace test.
type testFlags struct {
	run     string
	list    string
	verbose bool
}

// runTest runs the tests of the packages that args name, relative to workDir,
// on the simulator.
func runTest(args []string, workDir string, w io.Writer) error {
	flags, patterns, err := parseTestFlags(args)
	if err != nil {
		return err
	}
	tc, err := toolchain.New(workDir)
	if err != nil {
		return err
	}
	if goVersion := tc.GoVersion(); !toolchain.IsSupportedGoVersion(goVersion) {
		return fmt.Errorf("%s is not supported (supported: %s); select a supported Go with GOTOOLCHAIN, e.g. GOTOOLCHAIN=%s",
			goVersion, toolchain.SupportedGoVersions(), toolchain.LatestSupportedGoVersion())
	}
	pkgs, err := tc.ListPackages(patterns)
	if err != nil {
		return err
	}
	ctx := context.Background()
	// Compiled test binaries are cached in the user cache directory, if any.
	var cacheDir string
	if base, err := os.UserCacheDir(); err == nil {
		cacheDir = filepath.Join(base, "laplace")
	}
	var failed bool
	for _, pkg := range pkgs {
		if !handleTestPackage(ctx, tc, pkg, flags, cacheDir, w) {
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

// parseTestFlags splits args, which mix flags and package patterns as in go
// test, into the flags and the patterns. The patterns default to ".".
func parseTestFlags(args []string) (flags testFlags, patterns []string, err error) {
	fs := flag.NewFlagSet("laplace test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&flags.run, "run", "", "")
	fs.StringVar(&flags.list, "list", "", "")
	fs.BoolVar(&flags.verbose, "v", false, "")

	usageError := func(err error) error {
		if errors.Is(err, flag.ErrHelp) {
			// For -h and -help, print only the usage, as go test -h does.
			return ErrInvalidUsage.With(testUsage)
		}
		return ErrInvalidUsage.With(fmt.Sprintf("test: %v\n\n%s", err, testUsage))
	}
	if err := fs.Parse(args); err != nil {
		return testFlags{}, nil, usageError(err)
	}
	// fs.Parse stops at the first non-flag: take it as a pattern and parse the
	// rest again.
	for fs.NArg() > 0 {
		patterns = append(patterns, fs.Arg(0))
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			return testFlags{}, nil, usageError(err)
		}
	}
	if len(patterns) == 0 {
		patterns = []string{"."}
	}
	return flags, patterns, nil
}

// --- Per package ---

// defaultSeed is the seed of every run until -seed and -count choose seeds.
const defaultSeed uint64 = 0

// handleTestPackage builds the tests of pkg and loads them into a simulator,
// then writes to w, as go test does, the list of the tests with -list or the
// results of running them otherwise. It reports whether everything passed.
func handleTestPackage(ctx context.Context, tc *toolchain.Toolchain, pkg toolchain.Package, flags testFlags, cacheDir string, w io.Writer) bool {
	start := time.Now()
	wasm, err := tc.BuildPackageTest(pkg.ImportPath)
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
	sim, err := simulator.New(ctx, wasm, simulator.Config{CacheDir: cacheDir, WorkDir: pkg.Dir})
	if err != nil {
		fmt.Fprintln(w, err)
		return packageTestFailed(w, pkg, time.Time{}, " [setup failed]")
	}
	defer sim.Close(ctx)

	switch {
	case flags.list != "":
		return listPackageTest(ctx, sim, pkg, flags, start, w)
	default:
		return runPackageTest(ctx, sim, pkg, flags, start, w)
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
func listPackageTest(ctx context.Context, sim *simulator.Simulator, pkg toolchain.Package, flags testFlags, start time.Time, w io.Writer) bool {
	res, err := sim.Run(ctx, simulator.RunOptions{Seed: defaultSeed, ListPattern: flags.list})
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
func runPackageTest(ctx context.Context, sim *simulator.Simulator, pkg toolchain.Package, flags testFlags, start time.Time, w io.Writer) bool {
	tests, err := listTests(ctx, sim, flags.run)
	switch {
	case err != nil:
		fmt.Fprintln(w, err)
		return packageTestFailed(w, pkg, start, "")
	case len(tests) == 0:
		if flags.verbose {
			// go test -v shows these two lines, which the test binary prints.
			fmt.Fprintln(w, "testing: warning: no tests to run\nPASS")
		}
		return packageTestPassed(w, pkg, start, " [no tests to run]")
	}

	passed := true
	for _, test := range tests {
		res, err := sim.Run(ctx, simulator.RunOptions{Seed: defaultSeed, RunPattern: test.runPattern(), Verbose: flags.verbose})
		// A test binary that runs to the end prints PASS or FAIL as its last
		// line. Running the tests one at a time would repeat it, so it is
		// dropped and printed once at the end of the package, as in go test.
		out := res.Output
		switch {
		case err == nil && res.Status == simulator.StatusPassed:
			out = bytes.TrimSuffix(out, []byte("PASS\n"))
		case err == nil && res.Status == simulator.StatusFailed:
			out = bytes.TrimSuffix(out, []byte("FAIL\n"))
		}
		switch {
		case err != nil:
			w.Write(out)
			// The test binary exits with a code even on failures and panics, so
			// this means wasm itself stopped (a trap or a wazero error). Report it
			// as a laplace problem, apart from the output of the test.
			fmt.Fprintf(w, "laplace: %s stopped without an exit code: %v\n", test.name, err)
			passed = false
		case res.Status != simulator.StatusPassed:
			w.Write(out)
			passed = false
		case flags.verbose:
			w.Write(out)
		}
	}

	switch {
	case !passed:
		fmt.Fprintln(w, "FAIL")
		return packageTestFailed(w, pkg, start, "")
	case flags.verbose:
		fmt.Fprintln(w, "PASS")
		return packageTestPassed(w, pkg, start, "")
	default:
		return packageTestPassed(w, pkg, start, "")
	}
}

// --- Selecting the tests that match -run ---

// testToRun is a top-level test that matches -run, with the subtests to run
// in it.
type testToRun struct {
	name string // the name of the top-level test, such as "TestA"
	// subs are what follows the first / in the patterns of -run that match
	// this test, such as ["sub1"]. It is nil, to run all the subtests, if a
	// pattern without / matches.
	subs []string
}

// runPattern returns the -test.run value that runs only this test, with the
// subtests selected by -run. testing has no flag to select a test by its exact
// name, only the -test.run regexp, so ^TestA$, which matches only this test,
// is joined by / with the subtest parts of -run, which are regexps too.
// For example, {name: "TestA", subs: ["sub1", "sub2"]} gives
// ^TestA$/sub1|^TestA$/sub2.
func (t testToRun) runPattern() string {
	namePattern := "^" + regexp.QuoteMeta(t.name) + "$"
	if t.subs == nil {
		return namePattern
	}
	var patterns []string
	for _, sub := range t.subs {
		patterns = append(patterns, namePattern+"/"+sub)
	}
	return strings.Join(patterns, "|")
}

// testNameRe matches the names of test functions (tests, examples and fuzz
// tests).
var testNameRe = regexp.MustCompile(`^(Test|Example|Fuzz)\w*$`)

// listTests returns the top-level tests that match run, in source order.
func listTests(ctx context.Context, sim *simulator.Simulator, run string) ([]testToRun, error) {
	// -run such as "TestA/sub1|TestB" lists patterns separated by |, each
	// with the subtests after /. Split each pattern into the top-level part
	// and the subtest part.
	type runSpec struct {
		topLevelRe *regexp.Regexp // before the first /
		sub        string         // after the first /; empty, selecting all the subtests, without /
	}
	var specs []runSpec
	for _, pattern := range splitUnbracketed(run, '|') {
		levels := splitUnbracketed(pattern, '/')
		re, err := regexp.Compile(levels[0])
		if err != nil {
			return nil, fmt.Errorf("invalid -run %q: %w", run, err)
		}
		specs = append(specs, runSpec{topLevelRe: re, sub: strings.Join(levels[1:], "/")})
	}

	res, err := sim.Run(ctx, simulator.RunOptions{Seed: defaultSeed, ListPattern: "."})
	if err != nil {
		return nil, fmt.Errorf("listing tests: %w\n%s", err, res.Output)
	}
	if res.Status != simulator.StatusPassed {
		return nil, fmt.Errorf("listing tests:\n%s", res.Output)
	}
	// subsFor returns the subtest parts of the patterns that match name, and
	// ok false if none does. subs is nil, to run all the subtests, if a
	// pattern that selects all the subtests matches.
	subsFor := func(name string) (subs []string, ok bool) {
		for _, spec := range specs {
			if spec.topLevelRe.MatchString(name) {
				subs, ok = append(subs, spec.sub), true
			}
		}
		if slices.Contains(subs, "") {
			subs = nil
		}
		return subs, ok
	}

	var tests []testToRun
	// -test.list prints one name per line.
	for testName := range strings.SplitSeq(string(res.Output), "\n") {
		if !testNameRe.MatchString(testName) {
			continue // benchmarks, output of package initialization, and so on
		}
		if subs, ok := subsFor(testName); ok {
			tests = append(tests, testToRun{name: testName, subs: subs})
		}
	}
	return tests, nil
}

// splitUnbracketed splits s at the occurrences of sep outside [] and (). The
// character after \ never separates. These are the rules by which the testing
// package splits -test.run at | and /.
func splitUnbracketed(s string, sep byte) []string {
	var parts []string
	start := 0               // the start of the current part
	brackets, parens := 0, 0 // the depth in [] and ()
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++ // the next character never separates
		case c == '[':
			brackets++
		case c == ']' && brackets > 0:
			brackets--
		case c == '(' && brackets == 0:
			parens++
		case c == ')' && brackets == 0:
			parens--
		case c == sep && brackets == 0 && parens == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// --- Output ---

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
