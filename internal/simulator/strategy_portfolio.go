package simulator

import "fmt"

// portfolio runs each seed under one of several strategies, chosen from the
// seed alone, so that parallel workers mix strategies (as Coyote's portfolio
// mode does) and replaying a seed picks the same one.
var portfolio = []struct {
	name  string
	depth int
	new   newScheduler
}{
	{"random", 0, newRandom},
	{"pct", 1, newPCT},
	{"pct", 2, newPCT},
	{"pct", 3, newPCT},
	{"pos", 0, newPOS},
}

func newPortfolio(seed uint64, opt strategyOptions) scheduler {
	p := portfolio[portfolioIndex(seed)]
	opt.depth = p.depth
	return p.new(seed, opt)
}

func describePortfolio(seed uint64) string {
	p := portfolio[portfolioIndex(seed)]
	if p.depth > 0 {
		return fmt.Sprintf("%s(depth=%d)", p.name, p.depth)
	}
	return p.name
}

func portfolioIndex(seed uint64) int {
	return newRNG(seed, streamPortfolio).intn(len(portfolio))
}
