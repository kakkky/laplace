package simulator

// pctStrategy is Probabilistic Concurrency Testing (Burckhardt et al., ASPLOS 2010):
// goroutines get random distinct priorities, the highest-priority runnable
// goroutine always runs, and at depth-1 random steps the running goroutine's
// priority drops below all others.
type pctStrategy struct {
	r        *rng
	prio     map[uint64]int
	changeAt map[int]bool
	step     int
	low      int
	running  uint64
}

func newPCT(seed uint64, opt strategyOptions) scheduler {
	s := &pctStrategy{r: newRNG(seed, streamStrategy), prio: map[uint64]int{}, changeAt: map[int]bool{}}
	k := max(opt.steps, 1)
	for range max(opt.depth-1, 0) {
		s.changeAt[1+s.r.intn(k)] = true
	}
	return s
}

func (s *pctStrategy) priority(g uint64) int {
	p, ok := s.prio[g]
	if !ok {
		// New goroutines get a random priority above every demoted one.
		p = 1_000_000 + s.r.intn(1_000_000_000)
		s.prio[g] = p
	}
	return p
}

func (s *pctStrategy) demote(g uint64) {
	s.low--
	s.prio[g] = s.low
}

func (s *pctStrategy) Pick(goids []uint64) int {
	s.step++
	best := 0
	for i, g := range goids {
		if s.priority(g) > s.priority(goids[best]) {
			best = i
		}
	}
	if s.changeAt[s.step] {
		s.demote(goids[best])
		best = 0
		for i, g := range goids {
			if s.priority(g) > s.priority(goids[best]) {
				best = i
			}
		}
	}
	s.running = goids[best]
	return best
}

func (s *pctStrategy) Yield(goid uint64) bool {
	s.step++
	if s.changeAt[s.step] {
		s.demote(goid)
		return true
	}
	return false
}

func (s *pctStrategy) Preempted(goid uint64) { s.demote(goid) }
