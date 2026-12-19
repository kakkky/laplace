package multi

import (
	"sync"
	"testing"
	"time"
)

// TestA passes; it is here so that TestB does not run first. Under go test
// the state TestA leaves behind would change the world TestB runs in.
func TestA(t *testing.T) {
	var (
		mu sync.Mutex
		wg sync.WaitGroup
		m  = map[int]int{}
	)
	for i := range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(i) * time.Millisecond)
			mu.Lock()
			m[i]++
			mu.Unlock()
		}()
	}
	wg.Wait()
}

func TestB(t *testing.T) {
	var (
		n  int
		wg sync.WaitGroup
	)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n++
		}()
	}
	wg.Wait()
	if n != 2 {
		t.Fatalf("n = %d, want 2", n)
	}
}
