package simulator

import (
	"time"
)

type clock struct {
	now int64
	// wallStart is where the wall clock starts relative to the monotonic
	// clock, drawn per seed.
	wallStart int64
	// wallOffset shifts the wall clock (time.Now) relative to the monotonic
	// clock; clock faults change it to model NTP adjustments.
	wallOffset int64
	faults     *clockFaults
}

// clockFaults models wall-clock adjustments: the wall clock jumps forward or
// backward while the monotonic clock keeps running.
type clockFaults struct {
	e *execution
	r *rng
	// maxGap bounds the virtual time between jumps; it is drawn per seed so
	// that some runs see rare jumps and others frequent ones.
	maxGap int64
	next   int64
}

// The virtual clock starts at a fixed instant (the wall clock at an instant
// drawn per seed after it) and mostly advances when the
// guest sleeps with nothing else to run (wasi poll_oneoff), so time-based code
// runs as fast as the CPU allows and identically for a given seed.
const epoch = 1767225600_000000000

// 2026-01-01T00:00:00Z

// yieldTick advances time on sched_yield. Without it, a goroutine that waits
// by spinning on Gosched (as the runtime does for signal.Notify on wasip1)
// would keep the clock still forever.
const yieldTick = 100_000

// wallStartRange bounds how far after the epoch the wall clock starts. The
// start is drawn per seed, so that code that depends on the date, such as a
// schedule that fires at midnight on January 1, does not always see the same
// one, as it would not in reality; the monotonic clock still starts at the
// epoch.
const wallStartRange = int64(366 * 24 * time.Hour)

func newClock(e *execution, faults bool) clock {
	c := clock{now: epoch}
	c.wallStart = int64(newRNG(e.seed, streamWallStart).next() % uint64(wallStartRange))
	if faults {
		c.faults = newClockFaults(e)
	}
	return c
}

func (c *clock) walltime() (int64, int32) {
	t := c.now + c.wallStart + c.wallOffset
	return t / 1e9, int32(t % 1e9)
}

// readTick advances time on every read of the clock, as real time passes
// between two reads. Without it, code that polls the clock until a deadline,
// compares a deadline with a later time.Now, or spins on Gosched while
// another goroutine sleeps would see time stand still. The runtime reads the
// clock when it checks timers at each scheduling decision.
const readTick = 1000

func (c *clock) nanotime() int64 {
	c.advance(readTick)
	return c.now
}

func (c *clock) sleep(ns int64) {
	c.advance(ns)
}

func (c *clock) yield() { c.advance(yieldTick) }

func (c *clock) advance(ns int64) {
	c.now += ns
	if c.faults != nil {
		c.wallOffset += c.faults.jump(c.now)
	}
}

func (c *clock) elapsed() int64 { return c.now - epoch }

func newClockFaults(e *execution) *clockFaults {
	r := newRNG(e.seed, streamClock)
	f := &clockFaults{e: e, r: r}
	f.maxGap = []int64{int64(10 * time.Second), int64(time.Second), int64(100 * time.Millisecond)}[r.intn(3)]
	f.next = epoch + f.gap()
	return f
}

func (f *clockFaults) gap() int64 { return 1 + int64(f.r.next()%uint64(f.maxGap)) }

// jump returns how far the wall clock moves at virtual time now: an NTP step
// of milliseconds, or a manual or VM-resume correction of seconds to minutes.
func (f *clockFaults) jump(now int64) int64 {
	if now < f.next {
		return 0
	}
	f.next = now + f.gap()
	if !f.e.setupDone {
		return 0
	}
	var d time.Duration
	switch f.r.intn(3) {
	case 0:
		d = time.Duration(1+f.r.intn(999)) * time.Millisecond
	case 1:
		d = time.Duration(1+f.r.intn(59)) * time.Second
	default:
		d = time.Duration(1+f.r.intn(10)) * time.Minute
	}
	if f.r.chance(1, 2) {
		d = -d
	}
	f.e.countFault("clock")
	f.e.decide("clock", "wall clock jumps %v", d)
	return int64(d)
}
