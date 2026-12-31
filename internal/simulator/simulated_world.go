// Logic: assembles the parts of the simulated world from one seed, and finalizes the fingerprint
// of the run.

package simulator

import (
	"bytes"
	"context"
)

// simulatedWorld is the virtual world of one run of the test binary, decided by
// one seed. It answers the guest's requests (such as for randomness) as the
// seed decides.
type simulatedWorld struct {
	// rand is the guest's randomness.
	rand *rand
	// clock is the guest's clock.
	clock *clock
	// sched decides the goroutine to run next and when to preempt next.
	sched *sched
	// watchdog decides whether to stop a run that exceeds the real-time limit.
	watchdog *watchdog
	// fingerprint is the fingerprint of this run.
	fingerprint *fingerprint
	// out is stdout and stderr interleaved in the order they were written.
	out bytes.Buffer
}

// worldOptions configures a world. Run makes it from RunOptions.
type worldOptions struct {
	// seed decides everything the world does.
	seed uint64
	// strategy names the strategy to choose the goroutine to run next.
	strategy string
}

// worldKey is the key under which Run puts the run's simulatedWorld in ctx. An ABI
// function called by the guest takes the run's world from ctx and lets it answer.
type worldKey struct{}

func newSimulatedWorld(opts worldOptions) *simulatedWorld {
	f := newFingerprint()
	return &simulatedWorld{
		rand:        newRand(opts.seed, f),
		clock:       newClock(opts.seed, f),
		sched:       newSched(opts.seed, opts.strategy, f),
		watchdog:    newWatchdog(),
		fingerprint: f,
	}
}

// sumFingerprint returns the fingerprint of the final states of the parts and of
// the result of the run (its output and status). It is called once at the end of
// the run.
func (w *simulatedWorld) sumFingerprint(output []byte, status Status) uint64 {
	w.rand.addToFingerprint()
	w.clock.addToFingerprint()
	w.sched.addToFingerprint()
	return w.fingerprint.sum(output, status)
}

// shouldStop answers the guest's question whether to stop. It passes the virtual time to
// watchdog, which measures how the run went with it.
func (w *simulatedWorld) shouldStop() bool {
	return w.watchdog.shouldStop(w.clock.now)
}

// contextWithWorld returns ctx carrying w.
func contextWithWorld(ctx context.Context, w *simulatedWorld) context.Context {
	return context.WithValue(ctx, worldKey{}, w)
}

// worldFromContext returns the world put in ctx by contextWithWorld.
func worldFromContext(ctx context.Context) *simulatedWorld {
	return ctx.Value(worldKey{}).(*simulatedWorld)
}
