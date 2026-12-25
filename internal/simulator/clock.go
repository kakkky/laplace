package simulator

import (
	"time"

	"github.com/tetratelabs/wazero/sys"
)

const (
	// epoch is where the monotonic clock starts (2026-01-01T00:00:00Z).
	epoch = int64(1767225600 * time.Second)
	// readTick is how far the clock advances on every read, as real time passes
	// between two reads. Without it, a loop that reads the clock until a deadline,
	// or code that compares a deadline with a later time.Now, would see time stand
	// still.
	readTick = int64(time.Microsecond)
	// yieldTick is how far the clock advances on every sched_yield. It is larger
	// than readTick so that, while the guest spins on sched_yield, time reaches the
	// timers of other goroutines quickly.
	yieldTick = int64(100 * time.Microsecond)
	// wallOffsetRange bounds wallOffset. wallOffset is drawn per seed, so code that
	// depends on the date or the phase of a second (such as a cron job at midnight
	// on January 1) sees a different date and time per seed.
	wallOffsetRange = uint64(366 * 24 * time.Hour)
	// clockResolution answers the guest's clock_res_get: 1ns, as clock returns
	// nanoseconds as they are.
	clockResolution = sys.ClockResolution(1)
)

// clock is the guest's clock. When the guest sleeps, it skips the time instead of
// waiting. The wall clock runs with the monotonic clock, ahead of it by
// wallOffset.
type clock struct {
	// now is the monotonic clock in nanoseconds.
	now int64
	// wallOffset is how far the wall clock is ahead of the monotonic clock, in nanoseconds.
	wallOffset int64
	// fingerprint is where now is added at the end of the run.
	fingerprint *fingerprint
}

func newClock(seed uint64, f *fingerprint) *clock {
	return &clock{
		now:         epoch,
		wallOffset:  int64(newRandStream(seed, streamWallOffset).Uint64() % wallOffsetRange),
		fingerprint: f,
	}
}

// walltime answers the guest's clock_time_get for the realtime clock.
func (c *clock) walltime() (sec int64, nsec int32) {
	t := c.now + c.wallOffset
	return t / int64(time.Second), int32(t % int64(time.Second))
}

// nanotime answers the guest's clock_time_get for the monotonic clock. Only here
// does the clock advance by readTick: the runtime reads nanotime alone, as when it
// checks timers, and time.Now reads walltime and then nanotime, so the clock
// advances on either. walltime is computed from now, so the wall clock advances
// with it.
func (c *clock) nanotime() int64 {
	c.now += readTick
	return c.now
}

// nanosleep answers the wait of the guest's poll_oneoff: it advances the clock by ns instead of waiting.
func (c *clock) nanosleep(ns int64) {
	c.now += ns
}

// osyield answers the guest's sched_yield. The runtime on wasip1 waits for an
// internal note (as for signals with signal.Notify) by spinning on sched_yield and
// Gosched instead of sleeping (notetsleepg in runtime/lock_wasip1.go). nanosleep
// is not called meanwhile, so the clock advances here for the timers of other
// goroutines to expire.
func (c *clock) osyield() {
	c.now += yieldTick
}

// addToFingerprint adds the current time to the fingerprint; it is called at
// the end of the run. now sums up every read of the clock, every yield and every
// sleep skipped, so if any of them differ, so does the fingerprint.
func (c *clock) addToFingerprint() {
	c.fingerprint.add("now", c.now)
}
