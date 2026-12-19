// Package clock tracks how long a lease has been held.
package clock

import "time"

type Lease struct{ start int64 }

func Acquire() *Lease { return &Lease{start: time.Now().Unix()} }

// Held reports how long the lease has been held. The bug: it subtracts wall
// clock readings, which jump when the system clock is adjusted.
func (l *Lease) Held() time.Duration {
	return time.Duration(time.Now().Unix()-l.start) * time.Second
}
