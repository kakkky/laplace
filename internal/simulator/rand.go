package simulator

import (
	"encoding/binary"
	"math/rand/v2"
)

// From one seed, a separate random stream is made for each use (the guest's
// randomness, scheduling, fault injection...): newRand mixes these values into
// the ChaCha8 seed along with the seed. With separate streams, drawing more or
// fewer times for one use does not shift the streams of the others.
const (
	streamGuest      uint64 = iota // the guest's random_get
	streamWallOffset               // the offset of the wall clock
	// TODO: streamSched for choosing the goroutine to run next
	// TODO: streamNet for network faults
)

// newRand returns the random stream for the use stream under seed.
func newRand(seed, stream uint64) *rand.ChaCha8 {
	var chachaSeed [32]byte
	binary.LittleEndian.PutUint64(chachaSeed[0:], seed)
	binary.LittleEndian.PutUint64(chachaSeed[8:], stream)
	return rand.NewChaCha8(chachaSeed)
}
