package hang

import (
	"sync"
	"testing"
	"time"
)

// TestStuck never finishes: it waits for a lock it holds while a ticker keeps
// virtual time moving, so the runtime does not see a deadlock.
func TestStuck(t *testing.T) {
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
	go func() {
		for range tk.C {
		}
	}()
	var mu sync.Mutex
	mu.Lock()
	mu.Lock()
}
