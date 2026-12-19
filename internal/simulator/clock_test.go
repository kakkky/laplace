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
	if sec*1e9+int64(nsec) != c.now+c.wallStart {
		t.Fatal("wall clock and monotonic clock differ without clock faults")
	}
}

// The wall clock starts at an instant drawn per seed within a year of the
// epoch, the same for the same seed; the monotonic clock always starts at
// the epoch.
func TestWallClockStartsPerSeed(t *testing.T) {
	starts := map[int64]bool{}
	for seed := range uint64(20) {
		c := newClock(testSim(seed), false)
		again := newClock(testSim(seed), false)
		if c.wallStart != again.wallStart {
			t.Fatalf("seed %d: wall clock starts at %d and %d", seed, c.wallStart, again.wallStart)
		}
		if c.wallStart < 0 || c.wallStart >= wallStartRange || c.now != epoch {
			t.Fatalf("seed %d: wall clock starts %d after the epoch, monotonic at %d", seed, c.wallStart, c.now)
		}
		starts[c.wallStart] = true
	}
	if len(starts) < 10 {
		t.Errorf("20 seeds gave only %d wall clock starts", len(starts))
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
