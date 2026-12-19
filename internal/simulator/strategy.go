package simulator

import (
	"fmt"
	"sort"
)

// A scheduler decides, at every scheduling point of one run, which goroutine
// runs next and whether the running goroutine gives up the CPU at an
// interleaving point. Each strategy has its own, created for every run from
// the run's seed.
type scheduler interface {
	// Pick returns the index in goids of the goroutine to run next.
	Pick(goids []uint64) int
	// Yield reports whether the running goroutine goid should yield at an
	// interleaving point (a memory access in access mode).
	Yield(goid uint64) bool
	// Preempted is called when goid was forcibly preempted.
	Preempted(goid uint64)
}

// strategyOptions configure a strategy.
type strategyOptions struct {
	depth int // -pctdepth
	// steps is the number of scheduling points of a baseline run, for
	// strategies that place change points uniformly over a run.
	steps int
}

// newScheduler creates the scheduler of one run of a strategy.
type newScheduler func(seed uint64, opt strategyOptions) scheduler

// fifo runs goroutines in queue order and never yields. It is not one of the
// strategies: it takes the decisions of baseline runs.
type fifo struct{}

var strategies = map[string]newScheduler{
	"random":    newRandom,
	"pct":       newPCT,
	"pos":       newPOS,
	"portfolio": newPortfolio,
}

// Strategies returns the names accepted by Config.Strategy.
func Strategies() []string {
	var names []string
	for n := range strategies {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// DescribeStrategy names the strategy that runs seed, with its parameters,
// as in "pct(depth=2)". For portfolio it is the strategy chosen for seed.
func DescribeStrategy(name string, depth int, seed uint64) string {
	switch name {
	case "portfolio":
		return describePortfolio(seed)
	case "pct":
		return fmt.Sprintf("pct(depth=%d)", depth)
	}
	return name
}

// needsBaseline reports whether the strategy uses strategyOptions.steps.
func needsBaseline(name string) bool { return name == "pct" || name == "portfolio" }

func (fifo) Pick([]uint64) int { return 0 }

func (fifo) Yield(uint64) bool { return false }

func (fifo) Preempted(uint64) {}
