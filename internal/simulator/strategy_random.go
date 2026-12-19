package simulator

// randomStrategy picks uniformly and yields at an interleaving point with probability
// 1/yieldDen.
type randomStrategy struct{ r *rng }

const yieldDen = 4

func newRandom(seed uint64, _ strategyOptions) scheduler {
	return &randomStrategy{r: newRNG(seed, streamStrategy)}
}

func (s *randomStrategy) Pick(goids []uint64) int { return s.r.intn(len(goids)) }

func (s *randomStrategy) Yield(uint64) bool { return s.r.chance(1, yieldDen) }

func (s *randomStrategy) Preempted(uint64) {}
