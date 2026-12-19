package simulator

import (
	"testing"
	"time"
)

// The clock advances when the guest sleeps or yields, and a little on every
// read, as real time passes between two reads.
func TestClockAdvancesOnSleepYieldAndRead(t *testing.T) {
	e := testSim(1)
	c := newClock(e, false)
	if c.elapsed() != 0 {
		t.Fatalf("clock starts %d after the fixed epoch", c.elapsed())
	}
	c.sleep(int64(time.Second))
	c.yield()
	if got, want := c.elapsed(), int64(time.Second)+yieldTick; got != want {
		t.Fatalf("elapsed %d, want %d", got, want)
	}
	first := c.nanotime()
	if got := c.nanotime() - first; got != readTick {
		t.Fatalf("two reads %d apart, want %d", got, readTick)
	}
	sec, nsec := c.walltime()
	if sec*1e9+int64(nsec) != c.now {
		t.Fatal("wall clock and monotonic clock differ without clock faults")
	}
}

// Clock faults move the wall clock in both directions and leave the
// monotonic clock alone.
func TestClockFaultsJumpWallClockOnly(t *testing.T) {
	back, forward := false, false
	for seed := range uint64(30) {
		e := testSim(seed)
		e.clock = newClock(e, true)
		for range 2000 {
			before := e.clock.nanotime()
			off := e.clock.wallOffset
			e.clock.sleep(int64(50 * time.Millisecond))
			if e.clock.nanotime()-before != int64(50*time.Millisecond)+readTick {
				t.Fatal("monotonic clock moved by a clock fault")
			}
			switch d := e.clock.wallOffset - off; {
			case d < 0:
				back = true
			case d > 0:
				forward = true
			}
		}
		if e.faultCounts["clock"] == 0 {
			t.Errorf("seed %d: no clock fault in 100s of virtual time", seed)
		}
	}
	if !back || !forward {
		t.Errorf("wall clock jumped back=%v forward=%v, want both", back, forward)
	}
}

func TestClockFaultsWaitForSetup(t *testing.T) {
	e := testSim(3)
	e.setupDone = false
	e.clock = newClock(e, true)
	for range 1000 {
		e.clock.sleep(int64(100 * time.Millisecond))
	}
	if e.clock.wallOffset != 0 || e.faultCounts["clock"] != 0 {
		t.Fatal("wall clock jumped before setup completed")
	}
}
