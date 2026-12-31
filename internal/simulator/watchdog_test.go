package simulator

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWatchdog_ShouldStop checks that whether the timers of pretimeout and timeout fired decides
// the answer of shouldStop and how the run went from pretimeout until it stopped (state
// transitions).
func TestWatchdog_ShouldStop(t *testing.T) {
	t.Parallel()
	realStart := time.Unix(0, epoch)
	for _, tt := range []struct {
		name string
		// pretimedOut and timedOut are whether pretimeout and timeout are called around the two
		// calls to shouldStop: pretimeout before the first, and timeout before the second.
		pretimedOut bool
		timedOut    bool
		// wantShouldStop is the answer of the second shouldStop.
		wantShouldStop bool
		wantProgress   *Progress
	}{
		{
			name:           "neither pretimeout nor timeout: should not stop",
			pretimedOut:    false,
			timedOut:       false,
			wantShouldStop: false,
			wantProgress:   nil,
		},
		{
			name:           "pretimeout but not timeout: should not stop yet",
			pretimedOut:    true,
			timedOut:       false,
			wantShouldStop: false,
			wantProgress:   nil,
		},
		{
			name:           "pretimeout and then timeout: should stop, with the progress from the pretimeout",
			pretimedOut:    true,
			timedOut:       true,
			wantShouldStop: true,
			wantProgress: &Progress{
				Real:     time.Second,
				Virtual:  time.Hour,
				Activity: ActivityIdle,
			},
		},
		{
			name:           "timeout without a pretimeout: should stop, without the progress",
			pretimedOut:    false,
			timedOut:       true,
			wantShouldStop: true,
			wantProgress:   nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wd := newWatchdog()
			if tt.pretimedOut {
				wd.pretimeout(realStart)
			}
			assert.False(t, wd.shouldStop(epoch))
			if tt.timedOut {
				wd.timeout(realStart.Add(time.Second))
			}
			assert.Equal(t, tt.wantShouldStop, wd.shouldStop(epoch+int64(time.Hour)))
			assert.Equal(t, tt.wantProgress, wd.progress())
		})
	}
}

// TestWatchdog_ShouldStop_AfterStopped checks that once the guest is told to stop, it keeps being
// told to stop, and the progress stays as it was when it stopped.
func TestWatchdog_ShouldStop_AfterStopped(t *testing.T) {
	t.Parallel()
	realStart := time.Unix(0, epoch)
	wd := newWatchdog()
	wd.pretimeout(realStart)
	wd.shouldStop(epoch)
	wd.timeout(realStart.Add(time.Second))
	wd.shouldStop(epoch + int64(time.Hour))
	want := wd.progress()

	assert.True(t, wd.shouldStop(epoch+int64(2*time.Hour)))
	assert.Equal(t, want, wd.progress())
}

// TestWatchdog_Stopped checks that a run counts as stopped only once the guest is told to stop,
// not when timeout is called: the timer may call timeout right after the guest ended, and that
// run was not stopped.
func TestWatchdog_Stopped(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		// asked is whether the guest asks shouldStop after timeout.
		asked bool
		want  bool
	}{
		{
			name:  "timeout and then asked: stopped",
			asked: true,
			want:  true,
		},
		{
			name:  "timeout but never asked: not stopped",
			asked: false,
			want:  false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wd := newWatchdog()
			wd.timeout(time.Unix(0, epoch))
			if tt.asked {
				wd.shouldStop(epoch)
			}
			assert.Equal(t, tt.want, wd.stopped())
		})
	}
}

// TestWatchdog_Progress checks at the boundary that the Activity is ActivityIdle only when
// virtual time advanced faster than real time from pretimeout until the run stopped.
func TestWatchdog_Progress(t *testing.T) {
	t.Parallel()
	realStart := time.Unix(0, epoch)
	for _, tt := range []struct {
		name string
		// virtual is how far virtual time advanced from pretimeout until the run stopped. Real
		// time is always 1 second.
		virtual      time.Duration
		wantActivity Activity
	}{
		{
			name:         "virtual time ran ahead of real time: idle",
			virtual:      time.Second + 1,
			wantActivity: ActivityIdle,
		},
		{
			name:         "virtual time ran as fast as real time: busy",
			virtual:      time.Second,
			wantActivity: ActivityBusy,
		},
		{
			name:         "virtual time ran behind real time: busy",
			virtual:      time.Second - 1,
			wantActivity: ActivityBusy,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wd := newWatchdog()
			wd.pretimeout(realStart)
			wd.shouldStop(epoch)
			wd.timeout(realStart.Add(time.Second))
			wd.shouldStop(epoch + int64(tt.virtual))

			p := wd.progress()
			require.NotNil(t, p)
			assert.Equal(t, tt.wantActivity, p.Activity)
		})
	}
}
