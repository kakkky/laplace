// Package clock tracks how long a lease has been held.
package clock

import "time"

type Lease struct{ start time.Time }

func Acquire() *Lease { return &Lease{start: time.Now()} }

// Held reports how long the lease has been held, measured on the monotonic
// clock.
func (l *Lease) Held() time.Duration { return time.Since(l.start) }
