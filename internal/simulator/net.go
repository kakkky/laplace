package simulator

import "fmt"

// Actions understood by the patched net package (see the net patch).
const (
	netOK     = 0
	netRefuse = 1
	netDrop   = 2
	netReset  = 3

	evConnect = 1
	evWrite   = 2
)

// netFaults decides what happens to connection attempts and writes on the
// in-process network. Its intensity is drawn per seed ("swarm testing"), so
// that some runs see a few faults and others many.
type netFaults struct {
	on bool
	r  *rng
	// per mille probabilities
	delay, drop, reset, refuse int
	maxDelayMs                 int

	partFrom, partTo int64 // virtual time window of the partition
	side             map[string]bool
}

func newNetFaults(r *rng, on bool) netFaults {
	n := netFaults{on: on, r: r, side: map[string]bool{}}
	if !on {
		return n
	}
	level := r.intn(3) // 0: calm, 1: lossy, 2: hostile
	n.delay = []int{50, 200, 400}[level]
	n.drop = []int{0, 10, 40}[level]
	n.reset = []int{0, 10, 40}[level]
	n.refuse = []int{0, 20, 60}[level]
	n.maxDelayMs = []int{20, 200, 2000}[level]
	if level > 0 && r.chance(1, 2) {
		n.partFrom = int64(r.intn(2000)) * 1e6
		n.partTo = n.partFrom + int64(100+r.intn(3000))*1e6
	}
	return n
}

func (n *netFaults) partitioned(now int64, src, dst string) bool {
	if now < n.partFrom || now >= n.partTo {
		return false
	}
	return n.sideOf(src) != n.sideOf(dst)
}

func (n *netFaults) sideOf(addr string) bool {
	s, ok := n.side[addr]
	if !ok {
		s = n.r.chance(1, 2)
		n.side[addr] = s
	}
	return s
}

func (e *execution) netDecide(ev int, src, dst string, size int) (act int, delay int64) {
	n := &e.netFaults
	if !n.on || !e.setupDone {
		return netOK, 0
	}
	now := e.clock.elapsed()
	switch {
	case n.partitioned(now, src, dst):
		act = netDrop
		e.countFault("partition")
	case ev == evConnect && n.r.chance(n.refuse, 1000):
		act = netRefuse
		e.countFault("refuse")
	case ev == evWrite && n.r.chance(n.reset, 1000):
		act = netReset
		e.countFault("reset")
	case n.r.chance(n.drop, 1000):
		act = netDrop
		e.countFault("drop")
	case n.r.chance(n.delay, 1000):
		delay = int64(1+n.r.intn(n.maxDelayMs)) * 1e6
		e.countFault("delay")
	}
	if act != netOK || delay > 0 {
		e.decide("net", "%s %s -> %s: %s", evName(ev), src, dst, actName(act, delay))
	}
	return act, delay
}

func evName(ev int) string {
	if ev == evConnect {
		return "connect"
	}
	return "write"
}

func actName(act int, delay int64) string {
	switch act {
	case netRefuse:
		return "refused"
	case netDrop:
		return "dropped"
	case netReset:
		return "reset"
	}
	return fmt.Sprintf("delayed %dms", delay/1e6)
}
