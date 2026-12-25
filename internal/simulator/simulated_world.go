package simulator

import "bytes"

// simulatedWorld is the virtual world of one run of the test binary, decided by
// one seed. It answers the guest's requests (such as for randomness) as the
// seed decides.
type simulatedWorld struct {
	// rand is the guest's randomness.
	rand *rand
	// clock is the guest's clock.
	clock *clock
	// fingerprint is the fingerprint of this run.
	fingerprint *fingerprint
	// out is stdout and stderr interleaved in the order they were written.
	out bytes.Buffer
}

func newSimulatedWorld(seed uint64) *simulatedWorld {
	f := newFingerprint()
	return &simulatedWorld{
		rand:        newRand(seed, f),
		clock:       newClock(seed, f),
		fingerprint: f,
	}
}

// sumFingerprint returns the fingerprint of the final states of the parts and of
// the result of the run (its output and status). It is called once at the end of
// the run.
func (w *simulatedWorld) sumFingerprint(output []byte, status Status) uint64 {
	w.rand.addToFingerprint()
	w.clock.addToFingerprint()
	return w.fingerprint.sum(output, status)
}
