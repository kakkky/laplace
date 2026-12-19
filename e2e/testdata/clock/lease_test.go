package clock

import (
	"testing"
	"time"
)

func TestHeldTracksSleep(t *testing.T) {
	l := Acquire()
	var prev time.Duration
	for range 50 {
		time.Sleep(200 * time.Millisecond)
		h := l.Held()
		if h < prev {
			t.Fatalf("held for %v after %v: went backwards", h, prev)
		}
		prev = h
	}
	if prev > 11*time.Second {
		t.Fatalf("held for %v after sleeping 10s", prev)
	}
}
