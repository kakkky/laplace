package command

import (
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// status is a line on stderr that tells how far the runs are, since a package
// is reported only when it finishes. It is shown only when stderr is a
// terminal, and is cleared before anything else is written.
type status struct {
	w      io.Writer
	start  time.Time
	runs   atomic.Int64
	failed atomic.Int64

	mu    sync.Mutex
	shown bool
	stop  chan struct{}
	done  chan struct{}
}

// newStatus starts the status line on w, or returns nil when w is not a
// terminal or the output is -json. A nil status does nothing.
func newStatus(w io.Writer, json bool) *status {
	f, ok := w.(*os.File)
	if !ok || json {
		return nil
	}
	if fi, err := f.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	return startStatus(w, time.Second)
}

// startStatus shows the status line on w, updated every interval.
func startStatus(w io.Writer, every time.Duration) *status {
	s := &status{w: w, start: time.Now(), stop: make(chan struct{}), done: make(chan struct{})}
	go s.loop(every)
	return s
}

func (s *status) loop(every time.Duration) {
	defer close(s.done)
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-tick.C:
			s.mu.Lock()
			fmt.Fprintf(s.w, "\r\x1b[Klaplace: %d runs, %d failed, %v", s.runs.Load(), s.failed.Load(), time.Since(s.start).Round(time.Second))
			s.shown = true
			s.mu.Unlock()
		}
	}
}

// ran counts a finished run.
func (s *status) ran(failed bool) {
	if s == nil {
		return
	}
	s.runs.Add(1)
	if failed {
		s.failed.Add(1)
	}
}

// write writes b to w with the status line cleared.
func (s *status) write(w io.Writer, b []byte) {
	if s == nil {
		w.Write(b)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked()
	w.Write(b)
}

func (s *status) clearLocked() {
	if s.shown {
		fmt.Fprint(s.w, "\r\x1b[K")
		s.shown = false
	}
}

// close removes the status line.
func (s *status) close() {
	if s == nil {
		return
	}
	close(s.stop)
	<-s.done
	s.mu.Lock()
	s.clearLocked()
	s.mu.Unlock()
}
