package simulator

import (
	"context"
	"fmt"
)

// Exhaustive exploration is stateless model checking (as in CHESS): a run is
// a deterministic function of its scheduling decisions, so the decision tree
// is enumerated by re-running the program with a forced prefix of decisions
// and taking the default after it: the first goroutine in queue order, and no
// yield. Everything else (guest randomness, clock, faults) is fixed by
// running every schedule under seed 0.
//
// The search is bounded by delays (delay bounding, Emmi, Qadeer and
// Rakamaric, POPL 2011) rather than by CHESS's preemptions: every deviation
// from the default costs, picking the c-th goroutine in queue order costs c
// and a yield costs 1. With preemption bounding, picks after a goroutine
// blocks are free, and the orderings of the runtime's and the testing
// package's own goroutines multiply the space: a test with two goroutines
// needed more than 100000 runs. Schedules are explored in order of cost,
// all those with cost 0, then 1, up to DelayBound, each exactly once.

// decision is one decision of a run: option choice out of n.
type decision struct{ choice, n int }

// forced takes the decisions of a prefix, then the defaults, and records
// every decision it takes.
type forced struct {
	prefix []int
	trace  []decision
}

// schedule is a schedule not yet run: the decisions of a run up to at, then
// choice at at. Every schedule but the default one has exactly one parent:
// itself with its last deviation from the default undone.
type schedule struct {
	run        []int
	at, choice int
}

// scheduleEnumerator enumerates schedules in a fixed order. The index of a schedule in
// that order identifies it, so a schedule is replayed by enumerating up to its
// index again.
type scheduleEnumerator struct {
	// byCost[c] holds the schedules of cost c. A child costs more than its
	// parent, so byCost[c] is complete once the lower costs are explored.
	byCost  [][]schedule
	cost, i int
	count   int
	current []int
	running *forced
}

// DelayBound is the maximum cost of a schedule explored by Simulator.Exhaustive.
const DelayBound = 2

func (s *forced) next(n int) int {
	c := 0
	if i := len(s.trace); i < len(s.prefix) && s.prefix[i] < n {
		c = s.prefix[i]
	}
	s.trace = append(s.trace, decision{c, n})
	return c
}

func (s *forced) Pick(goids []uint64) int { return s.next(len(goids)) }

func (s *forced) Yield(uint64) bool { return s.next(2) == 1 }

func (s *forced) Preempted(uint64) {}

func (s schedule) prefix() []int {
	if s.run == nil {
		return nil
	}
	return append(s.run[:s.at:s.at], s.choice)
}

func newExhaustive() *scheduleEnumerator {
	e := &scheduleEnumerator{byCost: make([][]schedule, DelayBound+1)}
	e.byCost[0] = []schedule{{}}
	return e
}

// next returns the scheduler of the next schedule, or false when every
// schedule within DelayBound has been returned.
func (e *scheduleEnumerator) next() (*forced, bool) {
	for e.cost < len(e.byCost) && e.i == len(e.byCost[e.cost]) {
		e.cost, e.i = e.cost+1, 0
	}
	if e.cost == len(e.byCost) {
		return nil, false
	}
	e.current = e.byCost[e.cost][e.i].prefix()
	e.byCost[e.cost][e.i] = schedule{} // release the run's decisions
	e.i++
	e.running = &forced{prefix: e.current}
	return e.running, true
}

// index returns the index of the schedule last returned by Next.
func (e *scheduleEnumerator) index() int { return e.count }

// done records the decisions that the scheduler last returned by next took
// during its run, which determine the schedules derived from it.
func (e *scheduleEnumerator) done() {
	s := e.running
	e.count++
	run := make([]int, len(s.trace))
	for j, d := range s.trace {
		run[j] = d.choice
	}
	for j := len(e.current); j < len(run); j++ {
		for c := 1; c < s.trace[j].n && e.cost+c <= DelayBound; c++ {
			e.byCost[e.cost+c] = append(e.byCost[e.cost+c], schedule{run, j, c})
		}
	}
}

// Exhaustive runs the test binary with args under every schedule within
// DelayBound instead of under seeds, in a fixed order, at most maxRuns of
// them, and calls visit with each result, whose Seed is the schedule's index. It stops early when visit
// returns false, and reports whether every schedule was run.
func (sim *Simulator) Exhaustive(ctx context.Context, args []string, maxRuns int, visit func(*Result) bool) (complete bool) {
	ex := newExhaustive()
	for s, ok := ex.next(); ok; s, ok = ex.next() {
		if ex.index() == maxRuns || ctx.Err() != nil {
			return false
		}
		res := sim.run(ctx, Run{Args: args}, s)
		res.Seed = uint64(ex.index())
		ex.done()
		if !visit(res) {
			return false
		}
	}
	return true
}

// Schedule runs the test binary with args under the schedule with index n in
// the order of Exhaustive, enumerating the schedules again up to it.
func (sim *Simulator) Schedule(ctx context.Context, args []string, n uint64) *Result {
	ex := newExhaustive()
	for s, ok := ex.next(); ok; s, ok = ex.next() {
		res := sim.run(ctx, Run{Args: args}, s)
		if uint64(ex.index()) == n {
			res.Seed = n
			return res
		}
		ex.done()
	}
	return &Result{Seed: n, Err: fmt.Errorf("exhaustive: there is no schedule %d", n)}
}
