// Logic: decides whether to stop a run that exceeds the real-time limit, and sums up how it went
// just before it stopped.

package simulator

import (
	"sync/atomic"
	"time"
)

// The values of Activity.
const (
	ActivityIdle Activity = iota // the goroutines were mostly waiting, and only timers kept the run going
	ActivityBusy                 // it kept computing without waiting (only slow, or spinning)
)

// watchdog has the guest stop a run that exceeds the real-time limit. wasmRuntime holds the two
// timers that count real time, and they call pretimeout a little before the limit and timeout at
// the limit, from other goroutines. The guest asks shouldStop on every scheduling decision and,
// after timeout, prints the stacks of all goroutines and ends. How the run went from pretimeout
// to timeout decides whether the stopped run was waiting (idle) or computing (busy).
//
// When a run stops depends on real time, not on the seed, so watchdog adds nothing to the
// fingerprint.
type watchdog struct {
	// The two events, pretimeout and timeout, are each recorded on two clocks. Each is 0 until
	// its event happens.
	//
	// pretimeoutRealAt and timeoutRealAt are the real times (UnixNano) the timers fired at. The
	// goroutines of the timers write them, so they are atomic.
	pretimeoutRealAt atomic.Int64
	timeoutRealAt    atomic.Int64
	// pretimeoutVirtualAt and timeoutVirtualAt are the virtual times the guest noticed them at
	// (asked shouldStop for the first time after them). timeoutVirtualAt is also when the guest
	// was told to stop. The virtual clock starts at epoch, so they are never 0 once set.
	pretimeoutVirtualAt int64
	timeoutVirtualAt    int64
}

// Progress is how a run stopped by watchdog went from pretimeout until it stopped: the real time
// (Real), how far virtual time advanced meanwhile (Virtual), and whether, judging from them, it
// was waiting or computing (Activity).
type Progress struct {
	Real     time.Duration
	Virtual  time.Duration
	Activity Activity
}

// Activity is whether a stopped run was waiting or computing just before it stopped.
type Activity int

func newWatchdog() *watchdog {
	return &watchdog{}
}

// pretimeout records now, the real time the timer a little before the limit fired at.
func (wd *watchdog) pretimeout(now time.Time) {
	wd.pretimeoutRealAt.Store(now.UnixNano())
}

// timeout records now, the real time the timer at the limit fired at. When the guest asks
// shouldStop after it, it is told to stop.
func (wd *watchdog) timeout(now time.Time) {
	wd.timeoutRealAt.Store(now.UnixNano())
}

// shouldStop answers the guest's question whether to stop. While answering, it records
// virtualNow as the virtual time the guest noticed pretimeout and timeout at, to measure how the
// run went. Once it returns true, it keeps returning true.
func (wd *watchdog) shouldStop(virtualNow int64) bool {
	if wd.pretimeoutVirtualAt == 0 && wd.pretimeoutRealAt.Load() != 0 {
		wd.pretimeoutVirtualAt = virtualNow
	}
	if wd.timeoutVirtualAt == 0 && wd.timeoutRealAt.Load() != 0 {
		wd.timeoutVirtualAt = virtualNow
	}
	return wd.stopped()
}

// stopped reports whether the guest was told to stop. It is false if the guest ended before
// asking, even after timeout was called.
func (wd *watchdog) stopped() bool {
	return wd.timeoutVirtualAt != 0
}

// progress returns how the run went from pretimeout until it stopped, or nil if it did not stop
// or stopped without pretimeout.
//
// The Activity is ActivityIdle if virtual time advanced faster than real time, and ActivityBusy
// otherwise: the virtual clock skips to the next timer when every goroutine waits, and hardly
// advances while they compute.
func (wd *watchdog) progress() *Progress {
	if !wd.stopped() || wd.pretimeoutVirtualAt == 0 {
		return nil
	}
	p := &Progress{
		Real:     time.Duration(wd.timeoutRealAt.Load() - wd.pretimeoutRealAt.Load()),
		Virtual:  time.Duration(wd.timeoutVirtualAt - wd.pretimeoutVirtualAt),
		Activity: ActivityBusy,
	}
	if p.Virtual > p.Real {
		p.Activity = ActivityIdle
	}
	return p
}
