package simulator

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewClock(t *testing.T) {
	t.Parallel()
	// Whatever the seed, the monotonic clock starts at the epoch, and the wall clock less than a year after it.
	epochTime := time.Unix(0, epoch)
	lastWallStart := epochTime.Add(time.Duration(wallOffsetRange) - 1)
	for seed := range uint64(1000) {
		c := newClock(seed, newFingerprint())
		assert.Equal(t, epoch, c.now)
		assert.WithinRange(t, wallTime(t, c), epochTime, lastWallStart)
	}
}

// TestNewClock_Seed checks that the seed decides where the wall clock starts.
func TestNewClock_Seed(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name         string
		seed1, seed2 uint64
		assertWall   assert.ComparisonAssertionFunc
	}{
		{
			name:       "the same seed: the same wall clock",
			seed1:      7,
			seed2:      7,
			assertWall: assert.Equal,
		},
		{
			name:       "another seed: another wall clock",
			seed1:      7,
			seed2:      8,
			assertWall: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.assertWall(t, wallTime(t, newClock(tt.seed1, newFingerprint())), wallTime(t, newClock(tt.seed2, newFingerprint())))
		})
	}
}
func TestClock_Nanotime(t *testing.T) {
	t.Parallel()
	c := newClock(7, newFingerprint())
	first := c.nanotime()
	second := c.nanotime()
	assert.Equal(t, epoch+readTick, first, "a read advances the clock by readTick")
	assert.Equal(t, readTick, second-first, "every read advances the clock")
}

func TestClock_Nanosleep(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		ns   int64
	}{
		{
			name: "zero: does not advance",
			ns:   0,
		},
		{
			name: "a second: advances a second",
			ns:   int64(time.Second),
		},
		{
			name: "a day: advances a day at once",
			ns:   int64(24 * time.Hour),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newClock(7, newFingerprint())
			c.nanosleep(tt.ns)
			assert.Equal(t, epoch+tt.ns, c.now)
		})
	}
}

func TestClock_Osyield(t *testing.T) {
	t.Parallel()
	c := newClock(7, newFingerprint())
	c.osyield()
	c.osyield()
	assert.Equal(t, epoch+2*yieldTick, c.now)
}

func TestClock_Walltime(t *testing.T) {
	t.Parallel()
	// walltime returns the monotonic clock now plus the offset wallOffset, split into seconds and nanoseconds.
	for _, tt := range []struct {
		name       string
		now        int64
		wallOffset int64
		wantSec    int64
		wantNsec   int32
	}{
		{
			name:       "zero: zero",
			now:        0,
			wallOffset: 0,
			wantSec:    0,
			wantNsec:   0,
		},
		{
			name:       "1.5 seconds: 1 second and 500000000 nanoseconds",
			now:        int64(1500 * time.Millisecond),
			wallOffset: 0,
			wantSec:    1,
			wantNsec:   500_000_000,
		},
		{
			name:       "an offset of 2 seconds: added to now",
			now:        int64(1500 * time.Millisecond),
			wallOffset: int64(2 * time.Second),
			wantSec:    3,
			wantNsec:   500_000_000,
		},
		{
			name:       "fractions of now and the offset: carried over to the seconds",
			now:        int64(1700 * time.Millisecond),
			wallOffset: int64(500 * time.Millisecond),
			wantSec:    2,
			wantNsec:   200_000_000,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := &clock{now: tt.now, wallOffset: tt.wallOffset}
			sec, nsec := c.walltime()
			assert.Equal(t, tt.wantSec, sec)
			assert.Equal(t, tt.wantNsec, nsec)
		})
	}
}

func TestClock_AddToFingerprint(t *testing.T) {
	t.Parallel()
	base := newFingerprint()
	newClock(7, base).addToFingerprint()
	want := base.sum(nil, StatusPassed)
	for _, tt := range []struct {
		name string
		// act is what is done to the clock before it is added to the fingerprint.
		act       func(c *clock)
		assertSum assert.ComparisonAssertionFunc
	}{
		{
			name:      "the clock not advanced: the same fingerprint",
			act:       func(*clock) {},
			assertSum: assert.Equal,
		},
		{
			name:      "the clock read: another fingerprint",
			act:       func(c *clock) { c.nanotime() },
			assertSum: assert.NotEqual,
		},
		{
			name:      "the clock slept: another fingerprint",
			act:       func(c *clock) { c.nanosleep(10) },
			assertSum: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFingerprint()
			c := newClock(7, f)
			tt.act(c)
			c.addToFingerprint()
			tt.assertSum(t, want, f.sum(nil, StatusPassed))
		})
	}
}

// wallTime returns the wall clock of c as a time.Time.
func wallTime(t *testing.T, c *clock) time.Time {
	t.Helper()
	sec, nsec := c.walltime()
	return time.Unix(sec, int64(nsec))
}
