package simulator

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func testSim(seed uint64) *execution {
	return &execution{sim: &Simulator{}, seed: seed, faultCounts: map[string]int{}, setupDone: true, clock: clock{now: epoch}, hash: sha256.New()}
}

func TestNetFaultsOffDoesNothing(t *testing.T) {
	e := testSim(1)
	e.netFaults = newNetFaults(newRNG(1, streamNet), false)
	for range 1000 {
		if act, delay := e.netDecide(evWrite, "127.0.0.1:1", "127.0.0.1:2", 10); act != netOK || delay != 0 {
			t.Fatalf("fault injected with -faults net off: act %d delay %d", act, delay)
		}
	}
}

// Faults wait for laplace.SetupComplete when the test calls it.
func TestNetFaultsWaitForSetup(t *testing.T) {
	for seed := range uint64(50) {
		e := testSim(seed)
		e.setupDone = false
		e.netFaults = newNetFaults(newRNG(seed, streamNet), true)
		for range 200 {
			if act, delay := e.netDecide(evConnect, "a:1", "b:2", 0); act != netOK || delay != 0 {
				t.Fatalf("seed %d: fault before setup completed", seed)
			}
		}
	}
}

// Intensity is drawn per seed, so across seeds every kind of fault occurs,
// and some seeds inject none.
func TestNetFaultsVaryAcrossSeeds(t *testing.T) {
	total := map[string]int{}
	calm := 0
	for seed := range uint64(200) {
		e := testSim(seed)
		e.netFaults = newNetFaults(newRNG(seed, streamNet), true)
		for i := range 300 {
			e.clock.now = epoch + int64(i)*int64(10e6)
			e.netDecide(evConnect, "127.0.0.1:1", "127.0.0.1:2", 0)
			e.netDecide(evWrite, "127.0.0.1:1", "127.0.0.1:2", 10)
		}
		if e.faultCounts["drop"]+e.faultCounts["reset"]+e.faultCounts["refuse"]+e.faultCounts["partition"] == 0 {
			calm++
		}
		for k, v := range e.faultCounts {
			total[k] += v
		}
	}
	for _, k := range []string{"delay", "drop", "reset", "refuse", "partition"} {
		if total[k] == 0 {
			t.Errorf("no %s fault in 200 seeds", k)
		}
	}
	if calm == 0 {
		t.Error("every seed injected destructive faults; some should be calm")
	}
}

func TestPartitionSeparatesSidesOnlyDuringWindow(t *testing.T) {
	n := netFaults{on: true, r: newRNG(7, streamNet), side: map[string]bool{}, partFrom: 100, partTo: 200}
	// Find two addresses on different sides.
	a := "10.0.0.1:1"
	var b string
	for i := 2; b == ""; i++ {
		c := fmt.Sprintf("10.0.0.%d:1", i)
		if n.sideOf(c) != n.sideOf(a) {
			b = c
		}
	}
	if n.partitioned(50, a, b) || n.partitioned(200, a, b) {
		t.Error("partitioned outside the window")
	}
	if !n.partitioned(150, a, b) || !n.partitioned(150, b, a) {
		t.Error("not partitioned inside the window")
	}
	if n.partitioned(150, a, a) {
		t.Error("an address is partitioned from itself")
	}
}

func TestNetFaultsDeterministicForSeed(t *testing.T) {
	run := func() []int64 {
		e := testSim(42)
		e.netFaults = newNetFaults(newRNG(42, streamNet), true)
		var out []int64
		for i := range 500 {
			e.clock.now = epoch + int64(i)*int64(5e6)
			act, delay := e.netDecide(evWrite, "127.0.0.1:1", "127.0.0.1:2", 1)
			out = append(out, int64(act)<<56|delay)
		}
		return out
	}
	a, b := run(), run()
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("decision %d differs for the same seed", i)
		}
	}
}
