package command

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/kakkky/laplace/internal/simulator"
	"github.com/kakkky/laplace/internal/toolchain"
)

// testFlags are the flags of laplace test. Flags that go test also has keep
// their go test meaning, extended to seeds where needed.
type testFlags struct {
	count    int
	countSet bool
	seed     uint64
	hasSeed  bool
	strategy string
	pctdepth int
	// exhaustive enumerates schedules instead of exploring seeds; schedule
	// replays one of them.
	exhaustive  bool
	schedule    uint64
	hasSchedule bool
	strategySet bool
	preempt     string
	faults      simulator.Faults
	parallel    int
	failfast    bool
	verbose     bool
	json        bool
	race        bool
	tags        string
	// list prints the tests that match it instead of running them, as
	// go test -list does.
	list string

	// testArgs are passed to the test binary (-test.run=..., ...).
	testArgs []string
	packages []string
}

const testUsage = `usage: laplace test [packages] [flags]

laplace test builds the tests of each package for wasip1 and runs each test
function alone in a simulated world decided by a seed. Without -seed it
explores -count seeds per test; with -seed it replays one. Failing seeds are
saved under testdata/laplace/<Test> and replayed first on later runs.

Flags shared with go test (meaning extended to seeds):

	-count n       number of seeds to explore per test (default 1000)
	-parallel n    number of seeds to run at the same time (default GOMAXPROCS)
	-failfast      stop exploring at the first failing seed
	-v             print each seed; with -seed, print a timeline of the run
	-json          print results as JSON events, like go test -json
	-race          detect data races inside the simulation
	-tags list     build tags

Flags of laplace:

	-seed n        run only seed n (replay)
	-strategy s    random | pct | pos | portfolio (default random)
	-pctdepth d    bug depth targeted by pct (default 3)
	-preempt p     sync | call | access: where goroutines may be switched (default access)
	-faults list   comma-separated: net, disk, crash, clock (default none)
	-exhaustive    instead of seeds, run every schedule within a bound of delays,
	               at most -count of them, in a fixed order
	-schedule n    run only schedule n of -exhaustive (replay)

Flags passed to the test binary: -run, -skip, -timeout, -short, -shuffle,
-fullpath. -list prints the matching tests without running them, as with
go test.
`

// passthrough are go test flags forwarded to the test binary as -test.<name>.
var (
	passthroughString = []string{"run", "skip", "timeout", "shuffle"}
	passthroughBool   = []string{"short", "fullpath"}
)

var preempts = []string{"sync", "call", "access"}

var faultKinds = []string{"net", "disk", "crash", "clock"}

func parseTestFlags(args []string) (testFlags, error) {
	f := testFlags{}
	fs := flag.NewFlagSet("laplace test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.IntVar(&f.count, "count", 1000, "")
	fs.Uint64Var(&f.seed, "seed", 0, "")
	fs.StringVar(&f.strategy, "strategy", "random", "")
	fs.IntVar(&f.pctdepth, "pctdepth", 3, "")
	fs.StringVar(&f.preempt, "preempt", "access", "")
	fs.BoolVar(&f.exhaustive, "exhaustive", false, "")
	fs.Uint64Var(&f.schedule, "schedule", 0, "")
	faults := fs.String("faults", "", "")
	fs.IntVar(&f.parallel, "parallel", runtime.GOMAXPROCS(0), "")
	fs.BoolVar(&f.failfast, "failfast", false, "")
	fs.BoolVar(&f.verbose, "v", false, "")
	fs.BoolVar(&f.json, "json", false, "")
	fs.BoolVar(&f.race, "race", false, "")
	fs.StringVar(&f.tags, "tags", "", "")
	fs.StringVar(&f.list, "list", "", "")
	for _, n := range passthroughString {
		fs.String(n, "", "")
	}
	for _, n := range passthroughBool {
		fs.Bool(n, false, "")
	}

	// Like go test, packages and flags may be mixed. Everything after "--"
	// is a package.
	var tail []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, tail = args[:i], args[i+1:]
	}
	for {
		if err := fs.Parse(args); err != nil {
			return f, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		f.packages = append(f.packages, rest[0])
		args = rest[1:]
	}
	f.packages = append(f.packages, tail...)
	if len(f.packages) == 0 {
		f.packages = []string{"."}
	}

	var err error
	fs.Visit(func(fl *flag.Flag) {
		switch fl.Name {
		case "count":
			f.countSet = true
		case "seed":
			f.hasSeed = true
		case "schedule":
			f.hasSchedule = true
		case "strategy", "pctdepth":
			f.strategySet = true
		}
		if slices.Index(passthroughString, fl.Name) >= 0 || slices.Index(passthroughBool, fl.Name) >= 0 {
			f.testArgs = append(f.testArgs, "-test."+fl.Name+"="+fl.Value.String())
		}
	})
	switch {
	case f.count < 1:
		err = fmt.Errorf("invalid -count %d (want >= 1)", f.count)
	case f.pctdepth < 1:
		err = fmt.Errorf("invalid -pctdepth %d (want >= 1)", f.pctdepth)
	case f.parallel < 1:
		err = fmt.Errorf("invalid -parallel %d (want >= 1)", f.parallel)
	case slices.Index(simulator.Strategies(), f.strategy) < 0:
		err = fmt.Errorf("invalid -strategy %q (want %s)", f.strategy, strings.Join(simulator.Strategies(), ", "))
	case slices.Index(preempts, f.preempt) < 0:
		err = fmt.Errorf("invalid -preempt %q (want %s)", f.preempt, strings.Join(preempts, ", "))
	case f.hasSeed && f.countSet:
		err = errors.New("-seed and -count cannot be used together")
	case f.hasSchedule && f.countSet:
		err = errors.New("-schedule and -count cannot be used together")
	case f.hasSeed && (f.exhaustive || f.hasSchedule):
		err = errors.New("-seed cannot be used with -exhaustive or -schedule: an exhaustive run has no seed")
	case f.strategySet && (f.exhaustive || f.hasSchedule):
		err = errors.New("-strategy and -pctdepth cannot be used with -exhaustive or -schedule")
	}
	// -schedule replays a schedule of the exhaustive enumeration.
	f.exhaustive = f.exhaustive || f.hasSchedule
	if err != nil {
		return f, err
	}
	f.faults, err = parseFaults(*faults)
	return f, err
}

func parseFaults(v string) (simulator.Faults, error) {
	var f simulator.Faults
	if v == "" {
		return f, nil
	}
	for _, k := range strings.Split(v, ",") {
		switch strings.TrimSpace(k) {
		case "net":
			f.Net = true
		case "disk":
			f.Disk = true
		case "crash":
			f.Crash = true
		case "clock":
			f.Clock = true
		default:
			return f, fmt.Errorf("invalid -faults %q (want a comma-separated list of %s)", k, strings.Join(faultKinds, ", "))
		}
	}
	return f, nil
}

func formatFaults(f simulator.Faults) string {
	on := map[string]bool{"net": f.Net, "disk": f.Disk, "crash": f.Crash, "clock": f.Clock}
	var ks []string
	for _, k := range faultKinds {
		if on[k] {
			ks = append(ks, k)
		}
	}
	return strings.Join(ks, ",")
}

// reproFlags are the flags that determine the outcome of a seed, in the form
// they are printed in reproduce commands and saved seed files.
func (f testFlags) reproFlags() []string {
	out := []string{"-strategy", f.strategy, "-preempt", f.preempt}
	if f.exhaustive {
		out = []string{"-exhaustive", "-preempt", f.preempt}
	} else if f.strategy == "pct" {
		out = append(out, "-pctdepth", strconv.Itoa(f.pctdepth))
	}
	if fs := formatFaults(f.faults); fs != "" {
		out = append(out, "-faults", fs)
	}
	if f.race {
		out = append(out, "-race")
	}
	if f.tags != "" {
		out = append(out, "-tags", f.tags)
	}
	return out
}

// replaying reports whether one run is replayed (-seed or -schedule) instead
// of exploring.
func (f testFlags) replaying() bool { return f.hasSeed || f.hasSchedule }

// replayed is the seed or schedule to replay.
func (f testFlags) replayed() uint64 {
	if f.hasSchedule {
		return f.schedule
	}
	return f.seed
}

// runPattern is the -run pattern that selects the tests to explore.
func (f testFlags) runPattern() string {
	for _, a := range f.testArgs {
		if v, ok := strings.CutPrefix(a, "-test.run="); ok {
			return v
		}
	}
	return "."
}

// otherTestArgs are the arguments for the test binary other than -run. They
// are part of what a seed means, so they are repeated when it is replayed.
func (f testFlags) otherTestArgs() []string {
	var out []string
	for _, a := range f.testArgs {
		if !strings.HasPrefix(a, "-test.run=") {
			out = append(out, a)
		}
	}
	return out
}

// argsFor returns the arguments that run test alone. -test.v is always on so
// that a replay with -v runs the same program as the exploration did.
func (f testFlags) argsFor(test string) []string {
	args := append([]string{"-test.run=^" + test + "$", "-test.v=true"}, f.otherTestArgs()...)
	sort.Strings(args)
	return args
}

// savedFlags are the flags stored with a saved seed.
func (f testFlags) savedFlags() []string {
	out := f.reproFlags()
	for _, a := range f.otherTestArgs() {
		out = append(out, "-"+strings.TrimPrefix(a, "-test."))
	}
	return out
}

func (f testFlags) buildPreempt() toolchain.Preempt {
	switch f.preempt {
	case "sync":
		return toolchain.PreemptSync
	case "call":
		return toolchain.PreemptCall
	}
	return toolchain.PreemptAccess
}

func (f testFlags) simPreempt() simulator.Preempt {
	switch f.preempt {
	case "sync":
		return simulator.PreemptSync
	case "call":
		return simulator.PreemptCall
	}
	return simulator.PreemptAccess
}
