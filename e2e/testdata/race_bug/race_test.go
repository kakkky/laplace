package race_bug

import (
	"testing"
	"time"
)

// The flag is written and read without synchronization. The result of the
// test does not depend on the interleaving, so only the race detector can
// tell that something is wrong.
func TestUnsynchronizedFlag(t *testing.T) {
	var stop bool
	done := make(chan struct{})
	go func() {
		stop = true
		close(done)
	}()
	if stop {
		t.Log("stopped early")
	}
	<-done
	time.Sleep(time.Millisecond)
}
