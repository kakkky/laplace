package simulator

import (
	"maps"
	"slices"
)

// posStrategy is Partial Order Sampling (Yuan, Yang and Gu, CAV 2018), adapted to
// what the host can observe.
//
// In the paper every pending event (the next operation of each thread) has a
// random priority, the enabled event with the highest priority executes, and
// after an event executes the thread's next event gets a fresh priority, as do
// the pending events that race with the executed one (POS proper; BasicPOS
// re-samples only the executing thread's event).
//
// The host sees neither the operations nor their addresses, so:
//   - The pending event of a goroutine is whatever it does next; the priority
//     is kept per goroutine and re-sampled whenever the goroutine executes a
//     step (it is picked, or it passes an interleaving point without
//     yielding).
//   - Races are over-approximated: a goroutine that yielded at a memory
//     access has a pending access event, and any two access events are
//     assumed to race. Executing an access re-samples the priorities of all
//     goroutines with a pending access.
//   - At a yield point the host is not told which goroutines are runnable,
//     so the running goroutine is compared with the runnable set of the last
//     pick. If that set is unknown, it yields so that the next pick reveals
//     it.
//
// -pctdepth is not used: POS has no depth parameter.
type posStrategy struct {
	r       *rng
	prio    map[uint64]uint64
	access  map[uint64]bool // goroutines whose pending event is a memory access
	running uint64
	others  []uint64 // runnable goroutines other than running at the last pick
}

func newPOS(seed uint64, _ strategyOptions) scheduler {
	return &posStrategy{r: newRNG(seed, streamStrategy), prio: map[uint64]uint64{}, access: map[uint64]bool{}}
}

func (s *posStrategy) priority(g uint64) uint64 {
	p, ok := s.prio[g]
	if !ok {
		p = s.r.next()
		s.prio[g] = p
	}
	return p
}

// execute records that g executed its pending event.
func (s *posStrategy) execute(g uint64, access bool) {
	delete(s.access, g)
	if access {
		// Sorted so that the priorities drawn do not depend on map order.
		for _, h := range slices.Sorted(maps.Keys(s.access)) {
			s.prio[h] = s.r.next()
		}
	}
	s.prio[g] = s.r.next()
}

func (s *posStrategy) Pick(goids []uint64) int {
	best := 0
	for i, g := range goids {
		if s.priority(g) > s.priority(goids[best]) {
			best = i
		}
	}
	g := goids[best]
	s.running = g
	s.others = s.others[:0]
	for _, h := range goids {
		if h != g {
			s.others = append(s.others, h)
		}
	}
	s.execute(g, s.access[g])
	return best
}

func (s *posStrategy) Yield(goid uint64) bool {
	if goid != s.running || len(s.others) == 0 {
		s.access[goid] = true
		return true
	}
	p := s.priority(goid)
	for _, h := range s.others {
		if s.priority(h) > p {
			s.access[goid] = true
			return true
		}
	}
	s.execute(goid, true)
	return false
}

func (s *posStrategy) Preempted(uint64) {}
