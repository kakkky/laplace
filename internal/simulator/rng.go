package simulator

// rng is splitmix64: small, fast, and good enough to drive scheduling and
// fault decisions. Each concern gets its own stream so that, for example,
// adding a network fault does not shift every later scheduling decision.
type rng struct{ s uint64 }

func newRNG(seed, stream uint64) *rng {
	r := &rng{s: seed ^ (stream * 0x9e3779b97f4a7c15)}
	r.next()
	return r
}

func (r *rng) next() uint64 {
	r.s += 0x9e3779b97f4a7c15
	z := r.s
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *rng) intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(r.next() % uint64(n))
}

// chance reports true with probability num/den.
func (r *rng) chance(num, den int) bool { return r.intn(den) < num }

// Read fills p, for use as the guest's random_get source.
func (r *rng) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r.next())
	}
	return len(p), nil
}

const (
	streamGuest = iota + 1
	streamYield
	streamNet
	streamDisk
	streamClock
	streamCrash
	streamStrategy
	streamPortfolio
	streamWallStart
)
