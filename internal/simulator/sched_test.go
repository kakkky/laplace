package simulator

import (
	"maps"
	mathrand "math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewSched(t *testing.T) {
	t.Parallel()
	f := newFingerprint()
	for _, tt := range []struct {
		name      string
		strategy  string
		wantSched *sched
		wantPanic bool
	}{
		{
			name:     "random: a random strategy from the seed",
			strategy: schedStrategyRandom,
			wantSched: &sched{
				strategy:    &randomSchedStrategy{rand: mathrand.New(newRandStream(7, streamSched))},
				fingerprint: f,
			},
		},
		{
			name:     "fifo: a fifo strategy",
			strategy: schedStrategyFIFO,
			wantSched: &sched{
				strategy:    fifoSchedStrategy{},
				fingerprint: f,
			},
		},
		{
			name:     "empty: a random strategy, as the default",
			strategy: "",
			wantSched: &sched{
				strategy:    &randomSchedStrategy{rand: mathrand.New(newRandStream(7, streamSched))},
				fingerprint: f,
			},
		},
		{
			name:      "unknown: panics",
			strategy:  "dfs",
			wantPanic: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.wantPanic {
				assert.Panics(t, func() { newSched(7, tt.strategy, f) })
				return
			}
			assert.Equal(t, tt.wantSched, newSched(7, tt.strategy, f))
		})
	}
}

func TestSched_NextGoroutine(t *testing.T) {
	t.Parallel()
	const n = 10000
	runnable := []uint64{3, 1, 4, 5, 9}
	for _, tt := range []struct {
		name     string
		strategy string
		// wantNextShare is the share of n calls with runnable that return each goroutine as the next.
		wantNextShare map[uint64]float64
		// tolerance is how far the share may be from wantNextShare.
		tolerance float64
	}{
		{
			name:          "fifo: always the first, as plain Go",
			strategy:      schedStrategyFIFO,
			wantNextShare: map[uint64]float64{3: 1, 1: 0, 4: 0, 5: 0, 9: 0},
			tolerance:     0,
		},
		{
			name:          "random: each runnable goroutine with probability 1/5",
			strategy:      schedStrategyRandom,
			wantNextShare: map[uint64]float64{3: 0.2, 1: 0.2, 4: 0.2, 5: 0.2, 9: 0.2},
			// The standard deviation of each share is about 0.004, so an unbiased implementation stays within ±0.03.
			tolerance: 0.03,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			nextCounts := map[uint64]int{}
			for _, g := range nextGoroutines(t, newSched(7, tt.strategy, newFingerprint()), runnable, n) {
				nextCounts[g]++
			}
			assert.Subset(t, runnable, slices.Collect(maps.Keys(nextCounts)), "returns only runnable goroutines")
			for g, want := range tt.wantNextShare {
				assert.InDelta(t, want, float64(nextCounts[g])/n, tt.tolerance, "goroutine %d", g)
			}
		})
	}
}

// TestSched_NextGoroutine_Seed checks how the seed works on the sequence of
// nexts: the seed decides it with random, and it is the same whatever the seed
// with fifo.
func TestSched_NextGoroutine_Seed(t *testing.T) {
	t.Parallel()
	runnable := []uint64{3, 1, 4, 5, 9}
	for _, tt := range []struct {
		name         string
		strategy     string
		seed1, seed2 uint64
		assertNext   assert.ComparisonAssertionFunc
	}{
		{
			name:       "random with the same seed: the same nexts",
			strategy:   schedStrategyRandom,
			seed1:      7,
			seed2:      7,
			assertNext: assert.Equal,
		},
		{
			name:       "random with another seed: other nexts",
			strategy:   schedStrategyRandom,
			seed1:      7,
			seed2:      8,
			assertNext: assert.NotEqual,
		},
		{
			name:       "fifo with another seed: the same nexts",
			strategy:   schedStrategyFIFO,
			seed1:      7,
			seed2:      8,
			assertNext: assert.Equal,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			next1 := nextGoroutines(t, newSched(tt.seed1, tt.strategy, newFingerprint()), runnable, 100)
			next2 := nextGoroutines(t, newSched(tt.seed2, tt.strategy, newFingerprint()), runnable, 100)
			tt.assertNext(t, next1, next2)
		})
	}
}

func TestSched_NextPreemptCall(t *testing.T) {
	t.Parallel()
	const n = 10000
	for _, tt := range []struct {
		name     string
		strategy string
		// wantPreemptShare is the share of function entries at which it preempts.
		wantPreemptShare float64
		// tolerance is how far the share may be from wantPreemptShare.
		tolerance float64
	}{
		{
			name:             "fifo: never preempts, as plain Go",
			strategy:         schedStrategyFIFO,
			wantPreemptShare: 0,
			tolerance:        1e-9,
		},
		{
			name:             "random: preempts at each entry with probability 1/8",
			strategy:         schedStrategyRandom,
			wantPreemptShare: 1.0 / preemptCallDenom,
			// With 10000 preemptions the share varies by about 0.001, so a correct implementation stays within ±0.01.
			tolerance: 0.01,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			next := nextPreemptCalls(t, newSched(7, tt.strategy, newFingerprint()), n)
			assert.GreaterOrEqual(t, slices.Min(next), uint32(1), "there is no 0th entry")
			// The number of function entries passed during the n preemptions is the sum of the nexts.
			var entries uint64
			for _, e := range next {
				entries += uint64(e)
			}
			assert.InDelta(t, tt.wantPreemptShare, float64(n)/float64(entries), tt.tolerance)
		})
	}
}

// TestSched_NextPreemptCall_Seed checks how the seed works on the sequence of
// nexts: the seed decides it with random, and it is the same (never preempting)
// whatever the seed with fifo.
func TestSched_NextPreemptCall_Seed(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name         string
		strategy     string
		seed1, seed2 uint64
		assertNext   assert.ComparisonAssertionFunc
	}{
		{
			name:       "random with the same seed: the same nexts",
			strategy:   schedStrategyRandom,
			seed1:      7,
			seed2:      7,
			assertNext: assert.Equal,
		},
		{
			name:       "random with another seed: other nexts",
			strategy:   schedStrategyRandom,
			seed1:      7,
			seed2:      8,
			assertNext: assert.NotEqual,
		},
		{
			name:       "fifo with another seed: the same nexts",
			strategy:   schedStrategyFIFO,
			seed1:      7,
			seed2:      8,
			assertNext: assert.Equal,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			next1 := nextPreemptCalls(t, newSched(tt.seed1, tt.strategy, newFingerprint()), 100)
			next2 := nextPreemptCalls(t, newSched(tt.seed2, tt.strategy, newFingerprint()), 100)
			tt.assertNext(t, next1, next2)
		})
	}
}

func TestSched_AddToFingerprint(t *testing.T) {
	t.Parallel()
	base := newFingerprint()
	newSched(7, schedStrategyRandom, base).addToFingerprint()
	want := base.sum(nil, StatusPassed)
	for _, tt := range []struct {
		name string
		// act is what is done to the sched before it is added to the fingerprint.
		act       func(s *sched)
		assertSum assert.ComparisonAssertionFunc
	}{
		{
			name:      "nothing decided: the same fingerprint",
			act:       func(*sched) {},
			assertSum: assert.Equal,
		},
		{
			name:      "a goroutine decided: another fingerprint",
			act:       func(s *sched) { s.nextGoroutine([]uint64{1, 2}) },
			assertSum: assert.NotEqual,
		},
		{
			name:      "a preemption decided: another fingerprint",
			act:       func(s *sched) { s.nextPreemptCall() },
			assertSum: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFingerprint()
			s := newSched(7, schedStrategyRandom, f)
			tt.act(s)
			s.addToFingerprint()
			tt.assertSum(t, want, f.sum(nil, StatusPassed))
		})
	}
}

// nextGoroutines returns the results of calling nextGoroutine of s with goids n times.
func nextGoroutines(t *testing.T, s *sched, goids []uint64, n int) []uint64 {
	t.Helper()
	next := make([]uint64, n)
	for i := range next {
		next[i] = s.nextGoroutine(goids)
	}
	return next
}

// nextPreemptCalls returns the results of calling nextPreemptCall of s n times.
func nextPreemptCalls(t *testing.T, s *sched, n int) []uint32 {
	t.Helper()
	next := make([]uint32, n)
	for i := range next {
		next[i] = s.nextPreemptCall()
	}
	return next
}
