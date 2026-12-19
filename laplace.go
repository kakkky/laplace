// Package laplace provides deterministic simulation testing for Go.
//
// Tests run under the laplace command (laplace test) in a simulated world
// where goroutine scheduling, time, randomness, the network and the disk are
// all decided by a single seed. Ordinary tests need nothing from this package;
// it only adds what the testing package cannot express. Outside laplace every
// function is a no-op.
package laplace

import (
	"fmt"
	"strings"
)

// Enabled reports whether the program runs under laplace.
func Enabled() bool { return enabled() }

// Seed returns the seed of the current run, or 0 outside laplace.
func Seed() uint64 { return seed() }

// Restarted reports whether this run was restarted after an injected crash.
// The disk keeps what was synced before the crash, so a test typically
// branches on Restarted to verify recovery. Calling Restarted is what makes
// laplace inject crashes (with -faults crash).
func Restarted() bool { return restarted() }

// Sometimes asserts that cond is true at least once across all the runs of
// an exploration. It does not fail a single run; it fails the exploration if
// cond was never true, which usually means the faults or schedules never
// reached the situation the test is meant to cover. args are key-value pairs
// as in log/slog and are recorded with the event.
func Sometimes(cond bool, msg string, args ...any) { assert(kindSometimes, cond, msg, args) }

// Reachable asserts that this point is reached at least once across all the
// runs of an exploration.
func Reachable(msg string, args ...any) { assert(kindReachable, true, msg, args) }

// SetupComplete tells laplace that the test has finished setting up. Faults
// are injected only after it is called, so that setup does not fail for
// reasons the test does not care about. Tests that never call it get faults
// from the start.
func SetupComplete() { setupComplete() }

const (
	kindSometimes = iota
	kindReachable
)

func details(args []any) string {
	var b strings.Builder
	for i := 0; i < len(args); i += 2 {
		if i > 0 {
			b.WriteByte(' ')
		}
		if i+1 < len(args) {
			fmt.Fprintf(&b, "%v=%v", args[i], args[i+1])
		} else {
			fmt.Fprintf(&b, "!BADKEY=%v", args[i])
		}
	}
	return b.String()
}
