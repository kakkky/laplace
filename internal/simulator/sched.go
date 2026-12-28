package simulator

import (
	"fmt"
	mathrand "math/rand/v2"
)

// --- sched ---

// sched answers the guest's sched_next by deciding the goroutine to run next. It
// leaves the choice to a schedStrategy.
type sched struct {
	strategy schedStrategy
	// decided is how many times it has decided the goroutine to run next.
	decided int64
	// fingerprint is where decided is added at the end of the run.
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
func (s *sched) next(runnableGoids []uint64) uint64 {
	s.decided++
	return s.strategy.next(runnableGoids)
}

// addToFingerprint adds the number of decisions to the fingerprint. It is called
// at the end of the run.
func (s *sched) addToFingerprint() {
	s.fingerprint.add("sched_next", s.decided)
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

// schedStrategy is a search strategy that chooses the goroutine to run next among
// the runnable ones. One is made per run from its seed.
type schedStrategy interface {
	// next returns the ID of the goroutine to run next out of runnableGoids (the
	// IDs of the runnable goroutines). The first of runnableGoids is the one Go
	// would normally choose.
	next(runnableGoids []uint64) uint64
}

// randomSchedStrategy chooses uniformly among the runnable goroutines.
type randomSchedStrategy struct {
	rand *mathrand.Rand
}

func (s *randomSchedStrategy) next(runnableGoids []uint64) uint64 {
	return runnableGoids[s.rand.IntN(len(runnableGoids))]
}

// fifoSchedStrategy always chooses the goroutine Go would normally choose (the
// first one). It runs goroutines in the same order as plain Go and so explores
// nothing; it serves, for example, as a baseline for other strategies.
type fifoSchedStrategy struct{}

func (fifoSchedStrategy) next(runnableGoids []uint64) uint64 {
	return runnableGoids[0]
}
