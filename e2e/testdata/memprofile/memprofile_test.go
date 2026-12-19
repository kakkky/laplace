package memprofile

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

var sink []byte

// Goroutines that go to sleep grow the timer heap on the system stack, under
// mcall, and the memory profiler then unwinds the system stack through mcall.
// There, on wasm, the unwinder reads the g passed to mcall as a return PC.
// The large heap places the g where that value looks like a real PC.
func TestSleepersWithMemProfile(t *testing.T) {
	defer func(rate int) { runtime.MemProfileRate = rate }(runtime.MemProfileRate)
	runtime.MemProfileRate = 1
	sink = make([]byte, 300<<20)
	var wg sync.WaitGroup
	for i := range 20000 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(i) * time.Millisecond)
		}()
	}
	wg.Wait()
	sink = nil
	// The linker leaves memory profiling out of binaries that never read it.
	runtime.MemProfile(nil, false)
}
