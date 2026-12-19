package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kakkky/laplace/internal/simulator"
	"github.com/kakkky/laplace/internal/toolchain"
)

// reporter prints results in the shape of go test output, or with -json as
// events in the shape of go test -json (test2json): the text becomes
// "output" events and results become start, run, pass, fail and skip events,
// with laplace's own data under the Laplace key.
type reporter struct {
	w    io.Writer
	json bool
}

type event struct {
	Time    time.Time
	Action  string
	Package string       `json:",omitempty"`
	Test    string       `json:",omitempty"`
	Elapsed float64      `json:",omitempty"`
	Output  string       `json:",omitempty"`
	Laplace *laplaceInfo `json:",omitempty"`
}

type laplaceInfo struct {
	// Seed and Schedule are pointers because 0 is valid. A run has one of
	// them: a seed, or with -exhaustive the index of a schedule.
	Seed     *uint64 `json:",omitempty"`
	Schedule *uint64 `json:",omitempty"`
	// Strategy is the strategy that ran Seed; it differs from -strategy with
	// -strategy portfolio.
	Strategy         string         `json:",omitempty"`
	Steps            int            `json:",omitempty"`
	Seeds            int            `json:",omitempty"`
	Failed           int            `json:",omitempty"`
	Schedules        int            `json:",omitempty"`
	Complete         *bool          `json:",omitempty"`
	Faults           map[string]int `json:",omitempty"`
	Restarts         int            `json:",omitempty"`
	Nondeterministic bool           `json:",omitempty"`
	Reproduce        string         `json:",omitempty"`
	Saved            string         `json:",omitempty"`
}

func (r *reporter) emit(e event) {
	e.Time = time.Now()
	b, _ := json.Marshal(e)
	r.w.Write(append(b, '\n'))
}

// printf prints text, which becomes an output event of path and test with
// -json.
func (r *reporter) printf(path, test, format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	if !r.json {
		io.WriteString(r.w, s)
		return
	}
	for _, line := range strings.SplitAfter(s, "\n") {
		if line != "" {
			r.emit(event{Action: "output", Package: path, Test: test, Output: line})
		}
	}
}

func (r *reporter) start(path string) {
	if r.json {
		r.emit(event{Action: "start", Package: path})
	}
}

func (r *reporter) end(action, path string, d time.Duration, info *laplaceInfo) {
	if r.json {
		r.emit(event{Action: action, Package: path, Elapsed: d.Seconds(), Laplace: info})
	}
}

func (r *reporter) noTests(path string) {
	r.printf(path, "", "?   \t%s\t[no test files]\n", path)
	r.end("skip", path, 0, nil)
}

// buildError reports a build failure. Packages that cannot be built for
// wasip1 are skipped rather than failed, with the reason.
func (r *reporter) buildError(path string, err error, d time.Duration) bool {
	if errors.Is(err, toolchain.ErrUnsupported) {
		r.printf(path, "", "skip\t%s\t%s\n", path, strings.TrimPrefix(err.Error(), toolchain.ErrUnsupported.Error()+": "))
		r.end("skip", path, d, nil)
		return true
	}
	r.pkgFail(path, err.Error(), d)
	return false
}

// listed prints the names a test binary listed for -list, like go test.
func (r *reporter) listed(path string, names []byte, d time.Duration) {
	r.printf(path, "", "%s", names)
	r.printf(path, "", "ok  \t%s\t%s\n", path, seconds(d))
	r.end("pass", path, d, nil)
}

func (r *reporter) pkgFail(path, msg string, d time.Duration) {
	if msg != "" {
		r.printf(path, "", "%s\n", msg)
	}
	r.printf(path, "", "FAIL\t%s\t%s\n", path, seconds(d))
	r.end("fail", path, d, nil)
}

func (r *reporter) pkgOK(path string, tests, runs int, faults map[string]int, d time.Duration) {
	r.printf(path, "", "ok  \t%s\t%s\t%s, %s%s\n", path, seconds(d), plural(tests, "test"), plural(runs, "run"), faultSuffix(faults))
	r.end("pass", path, d, &laplaceInfo{Seeds: runs, Faults: faults})
}

func (r *reporter) pkgFailSummary(path string, tests, runs, failed int, faults map[string]int, d time.Duration) {
	r.printf(path, "", "FAIL\t%s\t%s\t%s, %s, %d failed%s\n", path, seconds(d), plural(tests, "test"), plural(runs, "run"), failed, faultSuffix(faults))
	r.end("fail", path, d, &laplaceInfo{Seeds: runs, Failed: failed, Faults: faults})
}

func (r *reporter) progress(path, test string, f testFlags, res *simulator.Result) {
	if !f.verbose {
		return
	}
	status := "PASS"
	if res.Failed() {
		status = "FAIL"
	}
	r.printf(path, test, "=== %s %s %d %s (%d steps)\n", strings.ToUpper(numberKind(f)), test, res.Seed, status, res.Steps)
}

// exhaustive summarizes -exhaustive.
func (r *reporter) exhaustive(path, test string, schedules int, complete bool) {
	how := "truncated at -count"
	if complete {
		how = fmt.Sprintf("complete up to %d delays", simulator.DelayBound)
	}
	msg := fmt.Sprintf("exhaustive: %s: %s explored (%s)\n", test, plural(schedules, "schedule"), how)
	if !r.json {
		io.WriteString(r.w, msg)
		return
	}
	r.emit(event{Action: "output", Package: path, Test: test, Output: msg, Laplace: &laplaceInfo{Schedules: schedules, Complete: &complete}})
}

// numberKind is what identifies a run: a seed, or with -exhaustive a
// schedule.
func numberKind(f testFlags) string {
	if f.exhaustive {
		return "schedule"
	}
	return "seed"
}

// strategyOf names the strategy that ran seed.
func strategyOf(f testFlags, seed uint64) string {
	if f.exhaustive {
		return "exhaustive"
	}
	return simulator.DescribeStrategy(f.strategy, f.pctdepth, seed)
}

// hungOutputLines is how much of the output of a hung run failure prints.
const hungOutputLines = 200

// failure prints a failing run and how to reproduce it. showOutput is false
// when the run's output was already printed.
func (r *reporter) failure(p toolchain.Package, f testFlags, test string, res *simulator.Result, saved string, nondeterministic, miscompiled, showOutput bool) {
	name := test
	path := p.ImportPath
	if r.json {
		r.emit(event{Action: "run", Package: path, Test: name})
	}
	pr := func(format string, args ...any) { r.printf(path, name, format, args...) }
	pr("--- FAIL: %s (%s=%d)\n", name, numberKind(f), res.Seed)
	switch {
	case res.Hung:
		pr("    run did not finish within %v of real time\n", runTimeout)
		switch p := res.Progress; {
		case p == nil:
			pr("    a loop that never reaches a scheduling point, or a deadlock the runtime cannot detect\n")
		case p.Idle():
			pr("    likely stuck: in its last %v it was idle, %v of virtual time passed with %d scheduling decisions, so only timers kept it going\n",
				p.Real.Round(time.Second), p.Virtual.Round(time.Millisecond), p.Steps)
		default:
			pr("    still busy: in its last %v it made %d scheduling decisions and %v of virtual time passed, so it may only be slow, or spinning\n",
				p.Real.Round(time.Second), p.Steps, p.Virtual.Round(time.Millisecond))
		}
	case res.Err != nil:
		pr("    %v\n", res.Err)
	}
	if showOutput {
		lines := strings.Split(strings.TrimRight(string(res.Output), "\n"), "\n")
		more := 0
		if res.Hung && len(lines) > hungOutputLines {
			// The goroutines of a hung run can be many thousands.
			lines, more = lines[:hungOutputLines], len(lines)-hungOutputLines
		}
		for _, line := range lines {
			if line == "FAIL" || line == "PASS" {
				continue
			}
			pr("    %s\n", line)
		}
		if more > 0 {
			pr("    ... %d more lines; replay the %s to see them all\n", more, numberKind(f))
		}
	}
	if nondeterministic {
		pr("    WARNING: replaying %s %d gave a different result; the run is not deterministic\n", numberKind(f), res.Seed)
	}
	if miscompiled {
		pr("    WARNING: on wazero's interpreter %s %d ends otherwise; the failure may come from wazero's compiler rather than the code under test\n", numberKind(f), res.Seed)
	}
	if res.Restarts > 0 {
		pr("    restarted %d time(s) after injected crashes\n", res.Restarts)
	}
	if fl := faultList(res.Faults); fl != "" {
		pr("    faults:    %s\n", fl)
	}
	strat := strategyOf(f, res.Seed)
	if f.strategy == "portfolio" && !f.exhaustive {
		pr("    strategy:  %s (chosen from the seed by -strategy portfolio)\n", strat)
	}
	repro := []string{"laplace", "test", relPackage(p), "-run", "'^" + test + "$'"}
	for _, a := range f.otherTestArgs() {
		name, val, _ := strings.Cut(strings.TrimPrefix(a, "-test."), "=")
		repro = append(repro, "-"+name+"='"+val+"'")
	}
	repro = append(repro, "-"+numberKind(f), strconv.FormatUint(res.Seed, 10))
	repro = append(repro, f.reproFlags()...)
	reproduce := strings.Join(repro, " ") + " -v"
	pr("    reproduce: %s\n", reproduce)
	if saved != "" {
		pr("    saved:     %s\n", saved)
	}
	if r.json {
		n := res.Seed
		info := &laplaceInfo{
			Strategy:         strat,
			Steps:            res.Steps,
			Faults:           res.Faults,
			Restarts:         res.Restarts,
			Nondeterministic: nondeterministic,
			Reproduce:        reproduce,
			Saved:            saved,
		}
		if f.exhaustive {
			info.Schedule = &n
		} else {
			info.Seed = &n
		}
		r.emit(event{Action: "fail", Package: path, Test: name, Laplace: info})
	}
}

func (r *reporter) unmetAssert(path, test string, a *simulator.Assert, runs int) {
	what := "Sometimes never satisfied"
	if a.Kind == "reachable" {
		what = "Reachable never reached"
	}
	r.printf(path, test, "--- FAIL: %s: %s: %q (%s, %d calls)\n", test, what, a.Message, plural(runs, "seed"), a.Hits)
}

// replay prints a single-seed run: the output, and with -v the timeline.
func (r *reporter) replay(p toolchain.Package, f testFlags, test string, res *simulator.Result) {
	path := p.ImportPath
	if f.verbose && len(res.Trace) > 0 {
		for _, e := range res.Trace {
			t := time.Duration(e.Time)
			if e.Kind == "output" {
				for _, line := range strings.SplitAfter(e.Text, "\n") {
					if line != "" {
						r.printf(path, "", "%12s  %s", t, line)
					}
				}
				continue
			}
			r.printf(path, "", "%12s  [%s] %s\n", t, e.Kind, e.Text)
		}
	} else {
		r.printf(path, "", "%s", res.Output)
	}
	if res.Failed() {
		r.failure(p, f, test, res, "", false, false, false)
	}
}

func faultList(faults map[string]int) string {
	ks := make([]string, 0, len(faults))
	for k := range faults {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	parts := make([]string, 0, len(ks))
	for _, k := range ks {
		parts = append(parts, fmt.Sprintf("%s %d", k, faults[k]))
	}
	return strings.Join(parts, ", ")
}

func faultSuffix(faults map[string]int) string {
	if len(faults) == 0 {
		return ""
	}
	return "\tfaults injected: " + faultList(faults)
}

func plural(n int, s string) string {
	if n == 1 {
		return "1 " + s
	}
	return fmt.Sprintf("%d %ss", n, s)
}

func seconds(d time.Duration) string { return fmt.Sprintf("%.3fs", d.Seconds()) }

// relPackage returns how the user would name p on the command line.
func relPackage(p toolchain.Package) string {
	wd, err := os.Getwd()
	if err == nil {
		if rel, err := filepath.Rel(wd, p.Dir); err == nil && !strings.HasPrefix(rel, "..") {
			if rel == "." {
				return "."
			}
			return "./" + filepath.ToSlash(rel)
		}
	}
	return p.ImportPath
}
