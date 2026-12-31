package simulator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewSimulatedWorld(t *testing.T) {
	t.Parallel()
	f := newFingerprint()
	for _, tt := range []struct {
		name      string
		opts      worldOptions
		wantWorld *simulatedWorld
	}{
		{
			name: "random: parts from the seed with a random scheduler",
			opts: worldOptions{seed: 7, strategy: schedStrategyRandom},
			wantWorld: &simulatedWorld{
				rand:        newRand(7, f),
				clock:       newClock(7, f),
				sched:       newSched(7, schedStrategyRandom, f),
				watchdog:    newWatchdog(),
				fingerprint: f,
			},
		},
		{
			name: "fifo: parts from the seed with a fifo scheduler",
			opts: worldOptions{seed: 7, strategy: schedStrategyFIFO},
			wantWorld: &simulatedWorld{
				rand:        newRand(7, f),
				clock:       newClock(7, f),
				sched:       newSched(7, schedStrategyFIFO, f),
				watchdog:    newWatchdog(),
				fingerprint: f,
			},
		},
		{
			name: "empty strategy: a random scheduler",
			opts: worldOptions{seed: 7, strategy: ""},
			wantWorld: &simulatedWorld{
				rand:        newRand(7, f),
				clock:       newClock(7, f),
				sched:       newSched(7, schedStrategyRandom, f),
				watchdog:    newWatchdog(),
				fingerprint: f,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newSimulatedWorld(tt.opts)
			assert.Equal(t, tt.wantWorld, w)
			// assert.Equal compares only the contents, so check apart that the parts share the fingerprint of the world.
			assert.Same(t, w.fingerprint, w.rand.fingerprint)
			assert.Same(t, w.fingerprint, w.clock.fingerprint)
			assert.Same(t, w.fingerprint, w.sched.fingerprint)
		})
	}
}

func TestSimulatedWorld_SumFingerprint(t *testing.T) {
	t.Parallel()
	want := newSimulatedWorld(worldOptions{seed: 7}).sumFingerprint([]byte("PASS"), StatusPassed)
	for _, tt := range []struct {
		name string
		// act is what is done to the world before closing its fingerprint.
		act       func(w *simulatedWorld)
		assertSum assert.ComparisonAssertionFunc
	}{
		{
			name:      "nothing done: the same fingerprint",
			act:       func(*simulatedWorld) {},
			assertSum: assert.Equal,
		},
		{
			name: "the guest reads randomness: another fingerprint",
			act: func(w *simulatedWorld) {
				_, err := w.rand.Read(make([]byte, 8))
				require.NoError(t, err)
			},
			assertSum: assert.NotEqual,
		},
		{
			name:      "the clock advances: another fingerprint",
			act:       func(w *simulatedWorld) { w.clock.osyield() },
			assertSum: assert.NotEqual,
		},
		{
			name:      "the scheduler chooses a goroutine: another fingerprint",
			act:       func(w *simulatedWorld) { w.sched.nextGoroutine([]uint64{1}) },
			assertSum: assert.NotEqual,
		},
		{
			name:      "the scheduler decides when to preempt: another fingerprint",
			act:       func(w *simulatedWorld) { w.sched.nextPreemptCall() },
			assertSum: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newSimulatedWorld(worldOptions{seed: 7})
			tt.act(w)
			tt.assertSum(t, want, w.sumFingerprint([]byte("PASS"), StatusPassed))
		})
	}
}

// TestNewSimulatedWorld_Streams checks that the guest reading randomness does not
// change the scheduler's choices. Each part has its own random stream, so after
// the guest reads 1000 bytes, the scheduler of the world still chooses the same
// goroutines as a scheduler made alone from the same seed.
func TestNewSimulatedWorld_Streams(t *testing.T) {
	t.Parallel()
	goids := []uint64{1, 2, 3, 4}
	want := nextGoroutines(t, newSched(7, schedStrategyRandom, newFingerprint()), goids, 50)

	w := newSimulatedWorld(worldOptions{seed: 7})
	_, err := w.rand.Read(make([]byte, 1000))
	require.NoError(t, err)
	assert.Equal(t, want, nextGoroutines(t, w.sched, goids, 50))
}
