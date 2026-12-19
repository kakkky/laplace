package e2e

import (
	"bytes"
	"encoding/json"
	"github.com/kakkky/laplace/internal/simulator"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// event is the part of a -json event that the test checks.
type event struct {
	Action  string
	Package string
	Test    string
	Laplace *struct {
		Seed      *uint64
		Seeds     int
		Failed    int
		Reproduce string
	}
}

func TestE2EFindsLostUpdate(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "counter", "-count", "300")
	if code != 1 {
		t.Fatalf("exit code %d, want 1\n%s", code, out)
	}
	seed := firstFailingSeed(t, out)
	for range 3 {
		out2, code2 := laplace(t, "counter", "-seed", strconv.FormatUint(seed, 10))
		if code2 != 1 || !bytes.Contains([]byte(out2), []byte("n = 1, want 2")) {
			t.Fatalf("replaying seed %d did not reproduce the failure (exit %d):\n%s", seed, code2, out2)
		}
	}
	// The timeline shows where the goroutines were switched: n++ is line 15.
	out3, _ := laplace(t, "counter", "-seed", strconv.FormatUint(seed, 10), "-v")
	if !strings.Contains(out3, "yields at a memory access in e2e/counter.TestLostUpdate.func1 (counter_test.go:15)") {
		t.Errorf("the timeline does not show where goroutines yield:\n%s", out3)
	}
}

func TestE2ESyncOnlyMissesLostUpdate(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "counter", "-count", "100", "-preempt", "sync")
	if code != 0 {
		t.Fatalf("with -preempt sync the lost update should be invisible; exit %d\n%s", code, out)
	}
}

func TestE2ENoFalsePositives(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "mutex", "-count", "200")
	if code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, out)
	}
}

func TestE2EStrategiesFindOrderingBug(t *testing.T) {
	t.Parallel()
	const bug = "a, b and c ran in that order"
	for _, s := range []string{"pct", "pos", "portfolio"} {
		t.Run(s, func(t *testing.T) {
			out, code := laplace(t, "ordering", "-strategy", s, "-count", "300")
			if code != 1 || !strings.Contains(out, bug) {
				t.Fatalf("exit code %d, want the ordering bug\n%s", code, out)
			}
			seed := firstFailingSeed(t, out)
			if s == "portfolio" {
				want := "strategy:  " + simulator.DescribeStrategy("portfolio", 0, seed)
				if !strings.Contains(out, want) {
					t.Errorf("output does not name the sub-strategy (%q)\n%s", want, out)
				}
			}
			out, code = laplace(t, "ordering", "-strategy", s, "-seed", strconv.FormatUint(seed, 10))
			if code != 1 || !strings.Contains(out, bug) {
				t.Fatalf("replaying seed %d did not reproduce (exit %d)\n%s", seed, code, out)
			}
		})
	}
}

var exhaustiveSummary = regexp.MustCompile(`exhaustive: \S+: (\d+) schedules explored \((complete|truncated)`)

func exhaustiveRun(t *testing.T, fixture string, args ...string) (out string, code int, schedules int, complete bool) {
	t.Helper()
	out, code = laplace(t, fixture, append([]string{"-exhaustive"}, args...)...)
	m := exhaustiveSummary.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no exhaustive summary in output:\n%s", out)
	}
	schedules, _ = strconv.Atoi(m[1])
	return out, code, schedules, m[2] == "complete"
}

var failingSchedule = regexp.MustCompile(`--- FAIL: \S+ \(schedule=(\d+)\)`)

func firstFailingSchedule(t *testing.T, out string) uint64 {
	t.Helper()
	m := failingSchedule.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no failing schedule in output:\n%s", out)
	}
	n, _ := strconv.ParseUint(m[1], 10, 64)
	return n
}

func TestE2EExhaustiveFindsLostUpdate(t *testing.T) {
	t.Parallel()
	out, code, n, complete := exhaustiveRun(t, "counter")
	if code != 1 || !strings.Contains(out, "n = 1, want 2") || !complete {
		t.Fatalf("exit code %d, want a lost update and a complete search\n%s", code, out)
	}
	sched := firstFailingSchedule(t, out)
	out2, _, n2, _ := exhaustiveRun(t, "counter")
	if sched2 := firstFailingSchedule(t, out2); sched2 != sched || n2 != n {
		t.Fatalf("second search found schedule %d of %d, first %d of %d", sched2, n2, sched, n)
	}
	out, code = laplace(t, "counter", "-run", "^TestLostUpdate$", "-schedule", strconv.FormatUint(sched, 10))
	if code != 1 || !strings.Contains(out, "n = 1, want 2") {
		t.Fatalf("replaying schedule %d did not reproduce (exit %d)\n%s", sched, code, out)
	}
}

func TestE2EExhaustiveMutexPasses(t *testing.T) {
	t.Parallel()
	out, code, _, complete := exhaustiveRun(t, "mutex")
	if code != 0 || !complete {
		t.Fatalf("exit code %d, want 0 and a complete search\n%s", code, out)
	}
}

func TestE2EExhaustiveStopsAtCount(t *testing.T) {
	t.Parallel()
	out, code, n, complete := exhaustiveRun(t, "mutex", "-count", "10")
	if code != 0 || n != 10 || complete {
		t.Fatalf("exit code %d, %d schedules, complete=%v; want 10 schedules, truncated\n%s", code, n, complete, out)
	}
}

func TestE2EJSON(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "counter", "-json", "-count", "300")
	if code != 1 {
		t.Fatalf("exit code %d, want 1\n%s", code, out)
	}
	var fail, pkgFail *event
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		var e event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line is not JSON: %q", line)
		}
		switch {
		case e.Action == "fail" && e.Test != "":
			fail = &e
		case e.Action == "fail":
			pkgFail = &e
		}
	}
	if fail == nil || fail.Test != "TestLostUpdate" || fail.Laplace == nil || fail.Laplace.Seed == nil || fail.Laplace.Reproduce == "" {
		t.Fatalf("no fail event for TestLostUpdate with a seed\n%s", out)
	}
	if pkgFail == nil || pkgFail.Package != "e2e/counter" || pkgFail.Laplace == nil || pkgFail.Laplace.Seeds != 300 || pkgFail.Laplace.Failed == 0 {
		t.Fatalf("no package fail event with the seed counts\n%s", out)
	}
}

// TestE2EStrategiesAreDeterministic replays the same seed twice under every
// strategy and compares the timelines, which list every decision.
func TestE2EStrategiesAreDeterministic(t *testing.T) {
	t.Parallel()
	timeline := func(out string) string {
		var keep []string
		for _, line := range strings.Split(out, "\n") {
			if !strings.HasPrefix(line, "ok  \t") && !strings.HasPrefix(line, "FAIL\t") {
				keep = append(keep, line)
			}
		}
		return strings.Join(keep, "\n")
	}
	for _, s := range simulator.Strategies() {
		t.Run(s, func(t *testing.T) {
			for _, seed := range []string{"0", "1", "2"} {
				a, _ := laplace(t, "ordering", "-strategy", s, "-seed", seed, "-v")
				b, _ := laplace(t, "ordering", "-strategy", s, "-seed", seed, "-v")
				if !strings.Contains(a, "[sched]") {
					t.Fatalf("no timeline in output:\n%s", a)
				}
				if timeline(a) != timeline(b) {
					t.Errorf("seed %s: two replays differ\n%s\n---\n%s", seed, a, b)
				}
			}
		})
	}
}

var reproduceLine = regexp.MustCompile(`reproduce: laplace test (.*)`)

// Each test is explored alone, so the printed reproduce command, which
// selects the test with -run, replays the very same world even when other
// tests in the package run before it under go test.
func TestE2EReproduceCommandInPackageWithManyTests(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "multi", "-count", "300")
	if code != 1 || !strings.Contains(out, "--- FAIL: TestB (seed=") || strings.Contains(out, "--- FAIL: TestA") {
		t.Fatalf("exit code %d, want TestB to fail alone\n%s", code, out)
	}
	m := reproduceLine.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no reproduce command\n%s", out)
	}
	args := strings.Fields(strings.ReplaceAll(m[1], "'", ""))[1:] // drop the package
	for range 3 {
		out2, code2 := laplace(t, "multi", args...)
		if code2 != 1 || !strings.Contains(out2, "n = 1, want 2") {
			t.Fatalf("reproduce command %q did not reproduce (exit %d)\n%s", m[1], code2, out2)
		}
	}
}

// A failing seed is saved and replayed first on the next run, and counted
// there; -seed replays only the seed it names.
func TestE2ESavedSeeds(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("end-to-end test")
	}
	dir := copyFixtures(t)
	out, code := laplaceIn(t, dir, nil, "counter", "-count", "300")
	if code != 1 {
		t.Fatalf("exit code %d, want 1\n%s", code, out)
	}
	seed := firstFailingSeed(t, out)

	out, code = laplaceIn(t, dir, nil, "counter", "-count", "1")
	if code != 1 || !regexp.MustCompile(`\d+ runs?, [1-9]\d* failed`).MatchString(out) {
		t.Fatalf("exit code %d, want the saved seed counted as a failed run\n%s", code, out)
	}

	out, code = laplaceIn(t, dir, nil, "counter", "-seed", strconv.FormatUint(seed, 10))
	if n := strings.Count(out, "(seed="); code != 1 || n != 1 {
		t.Fatalf("exit code %d and %d failures, want the named seed replayed once\n%s", code, n, out)
	}
}

// -list prints the tests without running them, as with go test.
func TestE2EListDoesNotRun(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "counter", "-list", ".")
	if code != 0 || !strings.Contains(out, "TestLostUpdate\n") || !strings.Contains(out, "ok  \te2e/counter") || strings.Contains(out, "run") {
		t.Fatalf("exit code %d, want the tests listed and none run\n%s", code, out)
	}
}
