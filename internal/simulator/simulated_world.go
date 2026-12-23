package simulator

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/rand/v2"
)

// From one seed, a separate random stream is made for each use (the guest's
// randomness, scheduling, fault injection...): newRand mixes these values into
// the ChaCha8 seed along with the seed. With separate streams, drawing more or
// fewer times for one use does not shift the streams of the others.
const (
	streamGuest uint64 = iota // the guest's random_get
	// TODO: streamWallStart for the start of the wall clock
	// TODO: streamSched for choosing the goroutine to run next
	// TODO: streamNet for network faults
)

// simulatedWorld is the virtual world of one run of the test binary, decided by
// one seed. It answers the guest's requests (such as for randomness) as the
// seed decides.
type simulatedWorld struct {
	// guestRand is the stream that answers the guest's random_get.
	guestRand *rand.ChaCha8
	// out is stdout and stderr interleaved in the order they were written.
	out bytes.Buffer
}

func newSimulatedWorld(seed uint64) *simulatedWorld {
	return &simulatedWorld{guestRand: newRand(seed, streamGuest)}
}

// randSource returns the io.Reader that answers the guest's random_get with
// bytes the seed decides. The Go runtime seeds the order of map iteration and
// the choices of select with them, so the seed decides those too.
func (w *simulatedWorld) randSource() io.Reader { return w.guestRand }

// newRand returns the random stream for the use stream under seed.
func newRand(seed, stream uint64) *rand.ChaCha8 {
	var chachaSeed [32]byte
	binary.LittleEndian.PutUint64(chachaSeed[0:], seed)
	binary.LittleEndian.PutUint64(chachaSeed[8:], stream)
	return rand.NewChaCha8(chachaSeed)
}
