package simulator

import (
	"slices"
	"testing"
)

// drive feeds a strategy a fixed sequence of scheduling points and returns
// its decisions.
func drive(s scheduler) []int {
	var out []int
	goids := []uint64{1, 2, 3, 4}
	for i := range 200 {
		k := s.Pick(goids)
		out = append(out, k)
		g := goids[k]
		if s.Yield(g) {
			out = append(out, -1)
		}
		if i%7 == 0 {
			s.Preempted(g)
		}
		goids = append(slices.Delete(slices.Clone(goids), k, k+1), g)
		if i%50 == 49 {
			goids = append(goids, uint64(10+i))
		}
	}
	return out
}

func TestStrategiesDeterministicForSeed(t *testing.T) {
	for name, newSched := range strategies {
		for seed := range uint64(20) {
			opt := strategyOptions{depth: 3, steps: 300}
			a, b := drive(newSched(seed, opt)), drive(newSched(seed, opt))
			if !slices.Equal(a, b) {
				t.Fatalf("%s: seed %d gave different decisions", name, seed)
			}
		}
	}
}

func TestPortfolioUsesEverySubStrategy(t *testing.T) {
	seen := map[string]bool{}
	for seed := range uint64(200) {
		seen[DescribeStrategy("portfolio", 0, seed)] = true
	}
	for _, want := range []string{"random", "pct(depth=1)", "pct(depth=2)", "pct(depth=3)", "pos"} {
		if !seen[want] {
			t.Errorf("no seed in 0..199 uses %s", want)
		}
	}
}

func TestForcedFollowsPrefixThenDefaults(t *testing.T) {
	s := &forced{prefix: []int{2, 1, 5}}
	got := []int{s.Pick([]uint64{1, 2, 3}), boolInt(s.Yield(1)), s.Pick([]uint64{1, 2}), s.Pick([]uint64{1, 2})}
	if want := []int{2, 1, 0, 0}; !slices.Equal(got, want) {
		t.Fatalf("decisions %v, want %v (an out-of-range choice falls back to 0)", got, want)
	}
	if want := []decision{{2, 3}, {1, 2}, {0, 2}, {0, 2}}; !slices.Equal(s.trace, want) {
		t.Fatalf("trace %v, want %v", s.trace, want)
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// A decision tree where each run makes two picks between two goroutines has
// 4 schedules; with DelayBound 2 every one of them is explored exactly once.
func TestExhaustiveVisitsEachScheduleOnce(t *testing.T) {
	ex := newExhaustive()
	seen := map[[2]int]int{}
	for s, ok := ex.next(); ok; s, ok = ex.next() {
		a := s.Pick([]uint64{1, 2})
		b := s.Pick([]uint64{1, 2})
		if ex.index() != len(seen) {
			t.Fatalf("index %d after %d schedules", ex.index(), len(seen))
		}
		seen[[2]int{a, b}]++
		ex.done()
	}
	if len(seen) != 4 {
		t.Fatalf("explored %v, want all 4 schedules", seen)
	}
	for k, n := range seen {
		if n != 1 {
			t.Errorf("schedule %v explored %d times", k, n)
		}
	}
}
