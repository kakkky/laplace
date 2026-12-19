package race_ok

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMutex(t *testing.T) {
	var (
		mu sync.Mutex
		n  int
		wg sync.WaitGroup
	)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mu.Lock()
			n++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if n != 4 {
		t.Fatalf("n = %d, want 4", n)
	}
}

func TestRWMutex(t *testing.T) {
	var (
		mu sync.RWMutex
		m  = map[int]int{}
		wg sync.WaitGroup
	)
	for i := range 3 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			mu.Lock()
			m[i] = i
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			mu.RLock()
			_ = m[i]
			mu.RUnlock()
		}()
	}
	wg.Wait()
	if len(m) != 3 {
		t.Fatalf("len(m) = %d, want 3", len(m))
	}
}

func TestChannels(t *testing.T) {
	var data [4]int
	unbuffered := make(chan int)
	buffered := make(chan int, 2)
	closed := make(chan struct{})
	go func() {
		data[0] = 1
		unbuffered <- 0
		data[1] = 1
		buffered <- 1
		data[2] = 1
		select {
		case buffered <- 2:
		case <-time.After(time.Second):
		}
		data[3] = 1
		close(closed)
	}()
	<-unbuffered
	_ = data[0]
	<-buffered
	_ = data[1]
	select {
	case <-buffered:
	case <-time.After(time.Hour):
		t.Fatal("timeout")
	}
	_ = data[2]
	<-closed
	if data != [4]int{1, 1, 1, 1} {
		t.Fatalf("data = %v", data)
	}
}

func TestOnce(t *testing.T) {
	var (
		once sync.Once
		cfg  map[string]string
		wg   sync.WaitGroup
	)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			once.Do(func() { cfg = map[string]string{"k": "v"} })
			if cfg["k"] != "v" {
				t.Error("config not initialized")
			}
		}()
	}
	wg.Wait()
}

func TestAtomicPublish(t *testing.T) {
	var (
		payload int
		ready   atomic.Bool
		count   atomic.Int64
		wg      sync.WaitGroup
	)
	go func() {
		payload = 42
		ready.Store(true)
	}()
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !ready.Load() {
				time.Sleep(time.Microsecond)
			}
			if payload != 42 {
				t.Errorf("payload = %d", payload)
			}
			count.Add(1)
		}()
	}
	wg.Wait()
	if count.Load() != 3 {
		t.Fatalf("count = %d", count.Load())
	}
}

func TestCond(t *testing.T) {
	var (
		mu    sync.Mutex
		cond  = sync.NewCond(&mu)
		queue []int
		done  = make(chan struct{})
	)
	go func() {
		defer close(done)
		mu.Lock()
		for len(queue) == 0 {
			cond.Wait()
		}
		queue = queue[1:]
		mu.Unlock()
	}()
	mu.Lock()
	queue = append(queue, 1)
	cond.Signal()
	mu.Unlock()
	<-done
}

func TestAfterFunc(t *testing.T) {
	var fired int
	done := make(chan struct{})
	fired = 1
	time.AfterFunc(time.Millisecond, func() {
		fired++
		close(done)
	})
	<-done
	if fired != 2 {
		t.Fatalf("fired = %d", fired)
	}
}

func TestPool(t *testing.T) {
	pool := sync.Pool{New: func() any { return new([64]byte) }}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := pool.Get().(*[64]byte)
			b[0] = byte(i)
			pool.Put(b)
		}()
	}
	wg.Wait()
}
