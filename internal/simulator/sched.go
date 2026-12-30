// Logic: decides the goroutine to run next and the function entry to preempt at next.

package simulator

import (
	"fmt"
	"math"
	mathrand "math/rand/v2"
)

// --- sched ---

// sched answers the guest's sched_next_goroutine by deciding the goroutine to run next,
// and sched_next_preempt_call by deciding when to preempt. It leaves the choices to a
// schedStrategy.
type sched struct {
	strategy schedStrategy
	// nextGoroutineDecided is how many times it has decided the goroutine to run next.
	nextGoroutineDecided int64
	// nextPreemptCallDecided is how many times it has decided when to preempt next.
	nextPreemptCallDecided int64
	// fingerprint is where the counts of decisions are added at the end of the run.
	fingerprint *fingerprint
}

// newSched makes from seed a sched that chooses by the strategy named strategy.
func newSched(seed uint64, strategy string, f *fingerprint) *sched {
	s := &sched{fingerprint: f}
	switch strategy {
	case schedStrategyRandom, "": // random by default
		s.strategy = &randomSchedStrategy{rand: mathrand.New(newRandStream(seed, streamSched))}
	case schedStrategyFIFO:
		s.strategy = fifoSchedStrategy{}
	default:
		panic(fmt.Sprintf("unknown strategy %q", strategy))
	}
	return s
}

// next returns the ID of the goroutine to run next out of runnableGoids (the IDs
// of the runnable goroutines).
func (s *sched) nextGoroutine(runnableGoids []uint64) uint64 {
	s.nextGoroutineDecided++
	return s.strategy.nextGoroutine(runnableGoids)
}

// nextPreemptCall returns at which entry (1 or more) to a function outside the
// standard library, counting from now, the next preemption happens.
func (s *sched) nextPreemptCall() uint32 {
	s.nextPreemptCallDecided++
	return s.strategy.nextPreemptCall()
}

// addToFingerprint adds the number of decisions to the fingerprint. It is called
// at the end of the run.
func (s *sched) addToFingerprint() {
	s.fingerprint.add("sched_next_goroutine", s.nextGoroutineDecided)
	s.fingerprint.add("sched_next_preempt_call", s.nextPreemptCallDecided)
}

// --- strategies to choose the goroutine to run next ---

const (
	// schedStrategyRandom names the strategy that chooses uniformly among the
	// runnable goroutines (randomSchedStrategy).
	schedStrategyRandom = "random"
	// schedStrategyFIFO names the strategy that always chooses the goroutine Go
	// would normally choose (fifoSchedStrategy).
	schedStrategyFIFO = "fifo"
)

// preemptCallDenom is the denominator of 1/preemptCallDenom, the chance that
// randomSchedStrategy preempts at each function entry.
const preemptCallDenom = 8

// schedStrategy is a search strategy that chooses the goroutine to run next among
// the runnable ones. One is made per run from its seed.
type schedStrategy interface {
	// next returns the ID of the goroutine to run next out of runnableGoids (the
	// IDs of the runnable goroutines). The first of runnableGoids is the one Go
	// would normally choose.
	nextGoroutine(runnableGoids []uint64) uint64
	// nextPreemptCall returns at which entry (1 or more) to a function outside
	// the standard library, counting from now, the next preemption happens.
	nextPreemptCall() uint32
}

// randomSchedStrategy chooses uniformly among the runnable goroutines.
type randomSchedStrategy struct {
	rand *mathrand.Rand
}

func (s *randomSchedStrategy) nextGoroutine(runnableGoids []uint64) uint64 {
	return runnableGoids[s.rand.IntN(len(runnableGoids))]
}

// nextPreemptCall draws the number of entries until the next preemption from a
// geometric distribution, so that each function entry preempts with chance
// 1/preemptCallDenom.
func (s *randomSchedStrategy) nextPreemptCall() uint32 {
	n := uint32(1)
	for s.rand.IntN(preemptCallDenom) != 0 {
		n++
	}
	return n
}

// fifoSchedStrategy always chooses the goroutine Go would normally choose (the
// first one). It runs goroutines in the same order as plain Go and so explores
// nothing; it serves, for example, as a baseline for other strategies.
type fifoSchedStrategy struct{}

func (fifoSchedStrategy) nextGoroutine(runnableGoids []uint64) uint64 {
	return runnableGoids[0]
}

// nextPreemptCall returns a count that is never reached in practice, so that it never preempts, as plain Go does.
func (fifoSchedStrategy) nextPreemptCall() uint32 {
	return math.MaxUint32
}
