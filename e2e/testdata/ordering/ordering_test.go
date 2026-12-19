package ordering

import (
	"sync"
	"testing"
)

// TestStages fails only when a, b and c run their critical sections in
// exactly that order. They are started in the opposite order, so running
// goroutines in queue order never fails: finding the bug needs two ordering
// constraints (a before b, b before c) to hold at once.
func TestStages(t *testing.T) {
	var (
		mu    sync.Mutex
		stage int
		wg    sync.WaitGroup
	)
	step := func(from int) {
		defer wg.Done()
		mu.Lock()
		if stage == from {
			stage = from + 1
		}
		mu.Unlock()
	}
	wg.Add(3)
	go step(2) // c
	go step(1) // b
	go step(0) // a
	wg.Wait()
	if stage == 3 {
		t.Fatal("a, b and c ran in that order")
	}
}
