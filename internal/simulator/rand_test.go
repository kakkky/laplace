package simulator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRand_Read(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		bytes int
	}{
		{
			name:  "no bytes: reads nothing",
			bytes: 0,
		},
		{
			name:  "32 bytes: fills all of them",
			bytes: 32,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			n, err := newRand(7, newFingerprint()).Read(make([]byte, tt.bytes))
			require.NoError(t, err)
			assert.Equal(t, tt.bytes, n)
		})
	}
}

// TestRand_Read_Seed checks that the seed decides the bytes read.
func TestRand_Read_Seed(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name         string
		seed1, seed2 uint64
		assertBytes  assert.ComparisonAssertionFunc
	}{
		{
			name:        "the same seed: the same bytes",
			seed1:       7,
			seed2:       7,
			assertBytes: assert.Equal,
		},
		{
			name:        "another seed: other bytes",
			seed1:       7,
			seed2:       8,
			assertBytes: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.assertBytes(t, readBytes(t, newRand(tt.seed1, newFingerprint()), 32), readBytes(t, newRand(tt.seed2, newFingerprint()), 32))
		})
	}
}

func TestNewRandStream(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name           string
		seed1, stream1 uint64
		seed2, stream2 uint64
		assertNumbers  assert.ComparisonAssertionFunc
	}{
		{
			name:          "the same seed and stream: the same numbers",
			seed1:         7,
			stream1:       streamSched,
			seed2:         7,
			stream2:       streamSched,
			assertNumbers: assert.Equal,
		},
		{
			name:          "another stream of the same seed: other numbers",
			seed1:         7,
			stream1:       streamSched,
			seed2:         7,
			stream2:       streamGuest,
			assertNumbers: assert.NotEqual,
		},
		{
			name:          "another seed of the same stream: other numbers",
			seed1:         7,
			stream1:       streamSched,
			seed2:         8,
			stream2:       streamSched,
			assertNumbers: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.assertNumbers(t, newRandStream(tt.seed1, tt.stream1).Uint64(), newRandStream(tt.seed2, tt.stream2).Uint64())
		})
	}
}

func TestRand_AddToFingerprint(t *testing.T) {
	t.Parallel()
	base := newFingerprint()
	newRand(7, base).addToFingerprint()
	want := base.sum(nil, StatusPassed)
	for _, tt := range []struct {
		name string
		// act is what is done to the rand before it is added to the fingerprint.
		act       func(r *rand)
		assertSum assert.ComparisonAssertionFunc
	}{
		{
			name:      "nothing read: the same fingerprint",
			act:       func(*rand) {},
			assertSum: assert.Equal,
		},
		{
			name:      "bytes read: another fingerprint",
			act:       func(r *rand) { readBytes(t, r, 8) },
			assertSum: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFingerprint()
			r := newRand(7, f)
			tt.act(r)
			r.addToFingerprint()
			tt.assertSum(t, want, f.sum(nil, StatusPassed))
		})
	}
}

// readBytes reads n bytes from r and returns them.
func readBytes(t *testing.T, r *rand, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	_, err := r.Read(b)
	require.NoError(t, err)
	return b
}
