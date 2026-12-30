// Logic: makes from a seed a separate random stream for each use.

package simulator

import (
	"encoding/binary"
	mathrand "math/rand/v2"
)

// From one seed, a separate random stream is made for each use (the guest's
// randomness, scheduling, fault injection...): newRandStream mixes these values into
// the ChaCha8 seed along with the seed. With separate streams, drawing more or
// fewer times for one use does not shift the streams of the others.
const (
	streamGuest      uint64 = iota // the guest's random_get
	streamWallOffset               // the offset of the wall clock
	streamSched                    // the goroutine to run next (sched_next_goroutine) and when to preempt (sched_next_preempt_call)
	// TODO: streamNet for network faults
)

// rand answers the guest's random_get with bytes the seed decides. The Go
// runtime seeds the order of map iteration and the choices of select with them,
// so the seed decides those too.
type rand struct {
	stream *mathrand.ChaCha8
	// read is how many bytes the guest has read in all.
	read int64
	// fingerprint is where read is added at the end of the run.
	fingerprint *fingerprint
}

func newRand(seed uint64, f *fingerprint) *rand {
	return &rand{stream: newRandStream(seed, streamGuest), fingerprint: f}
}

// Read implements io.Reader for wazero's WithRandSource.
func (r *rand) Read(p []byte) (int, error) {
	r.read += int64(len(p))
	return r.stream.Read(p)
}

// addToFingerprint adds how many bytes the guest has read to the fingerprint; it is called at the end of the run.
func (r *rand) addToFingerprint() {
	r.fingerprint.add("random_get", r.read)
}

// newRandStream returns the random stream for the use stream under seed.
func newRandStream(seed, stream uint64) *mathrand.ChaCha8 {
	var chachaSeed [32]byte
	binary.LittleEndian.PutUint64(chachaSeed[0:], seed)
	binary.LittleEndian.PutUint64(chachaSeed[8:], stream)
	return mathrand.NewChaCha8(chachaSeed)
}
