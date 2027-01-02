// Logic: splits the arguments of laplace test into flags and package patterns the same way as
// go test, and turns them into options.

package command

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/kakkky/laplace/internal/toolchain"
)

// preemptOptions are the names -preempt takes and their values.
var preemptOptions = []enumOption[toolchain.Preempt]{
	{"sync", toolchain.PreemptSync},
	{"call", toolchain.PreemptCall},
}

// testArgsParser reads the arguments of laplace test.
type testArgsParser struct{}

// testOptions are the options of a run of laplace test: its flags, and the
// settings of environment variables.
type testOptions struct {
	run     string
	list    string
	verbose bool
	// count is how many seeds each test function runs with.
	count int
	// seed is the seed that the -count seeds count up from (-seed), or nil if it is not given.
	// Without it, the corpus runs and the -count seeds count up from a random one.
	seed *uint64
	// preempt is where goroutines may be preempted (-preempt).
	preempt *enumFlag[toolchain.Preempt]
	// parallel is the number of seed runs that may run at the same time (-parallel).
	parallel int
	// failfast is whether one failure starts no new seed or test of the package (-failfast).
	failfast bool
	// checkDeterminism runs each seed twice to check that the runs are the same.
	// It is not a flag but a diagnostic setting that runTest takes from the
	// environment variable LAPLACE_CHECK_DETERMINISM=1.
	checkDeterminism bool
	// runTimeout is the real time one run may take. It is not a flag: runTest takes it from the
	// environment variable LAPLACE_RUNTIMEOUT (defaultRunTimeout without it).
	runTimeout time.Duration
}

// enumOption is one of the names an enumFlag takes, with its value.
type enumOption[T comparable] struct {
	name  string
	value T
}

// enumFlag is a flag that takes one of a fixed set of names. It implements
// flag.Value, so FlagSet.Var takes it, checks the name and turns it into its
// value. String returns the name of the current value, which can go as it is
// into a command that reproduces a failure.
type enumFlag[T comparable] struct {
	options []enumOption[T]
	value   T
}

// newTestArgsParser makes a testArgsParser.
func newTestArgsParser() *testArgsParser {
	return &testArgsParser{}
}

// parse splits args, which mix flags and package patterns as in go test, into
// the options they give and the patterns. The patterns default to ".".
func (p *testArgsParser) parse(args []string) (testOpts testOptions, patterns []string, err error) {
	fs := flag.NewFlagSet("laplace test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&testOpts.run, "run", "", "")
	fs.StringVar(&testOpts.list, "list", "", "")
	fs.BoolVar(&testOpts.verbose, "v", false, "")
	fs.IntVar(&testOpts.count, "count", 1, "")
	fs.Func("seed", "", func(s string) error {
		n, err := strconv.ParseUint(s, 0, 64)
		if err != nil {
			return err
		}
		testOpts.seed = &n
		return nil
	})
	testOpts.preempt = newEnumFlag("sync", preemptOptions)
	fs.Var(testOpts.preempt, "preempt", "")
	fs.IntVar(&testOpts.parallel, "parallel", runtime.GOMAXPROCS(0), "")
	fs.BoolVar(&testOpts.failfast, "failfast", false, "")

	usageError := func(err error) error {
		if errors.Is(err, flag.ErrHelp) {
			// For -h and -help, print only the usage, as go test -h does.
			return ErrInvalidUsage.With(testUsage)
		}
		return ErrInvalidUsage.With(fmt.Sprintf("test: %v\n\n%s", err, testUsage))
	}
	if err := fs.Parse(args); err != nil {
		return testOptions{}, nil, usageError(err)
	}
	// fs.Parse stops at the first non-flag: take it as a pattern and parse the
	// rest again.
	for fs.NArg() > 0 {
		patterns = append(patterns, fs.Arg(0))
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			return testOptions{}, nil, usageError(err)
		}
	}
	if testOpts.count < 1 {
		return testOptions{}, nil, usageError(fmt.Errorf("invalid -count %d (want >= 1)", testOpts.count))
	}
	if testOpts.parallel < 1 {
		return testOptions{}, nil, usageError(fmt.Errorf("invalid -parallel %d (want >= 1)", testOpts.parallel))
	}
	if len(patterns) == 0 {
		patterns = []string{"."}
	}
	return testOpts, patterns, nil
}

// reproduceFlags returns the flags of a command that reproduces the run of the
// tests of runPattern with seed. Flags at their defaults are left out.
func (o testOptions) reproduceFlags(runPattern string, seed uint64) string {
	flags := fmt.Sprintf("-run '%s' -seed %d", runPattern, seed)
	switch o.preempt.value {
	case toolchain.PreemptSync:
	case toolchain.PreemptCall:
		flags += " -preempt " + o.preempt.String()
	}
	return flags
}

// newEnumFlag makes an enumFlag that takes one of options and starts with the value of def.
func newEnumFlag[T comparable](def string, options []enumOption[T]) *enumFlag[T] {
	f := &enumFlag[T]{options: options}
	if err := f.Set(def); err != nil {
		panic(err)
	}
	return f
}

func (f *enumFlag[T]) Set(name string) error {
	var names []string
	for _, opt := range f.options {
		if opt.name == name {
			f.value = opt.value
			return nil
		}
		names = append(names, opt.name)
	}
	return fmt.Errorf("want %s", strings.Join(names, " or "))
}

func (f *enumFlag[T]) String() string {
	for _, opt := range f.options {
		if opt.value == f.value {
			return opt.name
		}
	}
	return ""
}
