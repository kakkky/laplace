package simulator

import (
	"bytes"
	"math/rand/v2"
)

// simulatedWorld is the virtual world of one run of the test binary, decided by
// one seed. It answers the guest's requests (such as for randomness) as the
// seed decides.
type simulatedWorld struct {
	// rand answers the guest's random_get with bytes the seed decides. The Go
	// runtime seeds the order of map iteration and the choices of select with
	// them, so the seed decides those too.
	rand *rand.ChaCha8
	// clock is the guest's clock.
	clock *clock
	// out is stdout and stderr interleaved in the order they were written.
	out bytes.Buffer
}

func newSimulatedWorld(seed uint64) *simulatedWorld {
	return &simulatedWorld{
		rand:  newRand(seed, streamGuest),
		clock: newClock(seed),
	}
}
