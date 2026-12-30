package simulator

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFingerprint_Add(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		// add1 and add2 are the calls to add on each of the two fingerprints to compare.
		add1, add2 func(f *fingerprint)
		assertSum  assert.ComparisonAssertionFunc
	}{
		{
			name:      "the same kind and value: the same fingerprint",
			add1:      func(f *fingerprint) { f.add("now", 1) },
			add2:      func(f *fingerprint) { f.add("now", 1) },
			assertSum: assert.Equal,
		},
		{
			name:      "another kind: another fingerprint",
			add1:      func(f *fingerprint) { f.add("now", 1) },
			add2:      func(f *fingerprint) { f.add("random_get", 1) },
			assertSum: assert.NotEqual,
		},
		{
			name:      "another value: another fingerprint",
			add1:      func(f *fingerprint) { f.add("now", 1) },
			add2:      func(f *fingerprint) { f.add("now", 2) },
			assertSum: assert.NotEqual,
		},
		{
			name: "one more add: another fingerprint",
			add1: func(f *fingerprint) { f.add("now", 1) },
			add2: func(f *fingerprint) {
				f.add("now", 1)
				f.add("now", 1)
			},
			assertSum: assert.NotEqual,
		},
		{
			name:      "no add: another fingerprint",
			add1:      func(f *fingerprint) { f.add("now", 1) },
			add2:      func(*fingerprint) {},
			assertSum: assert.NotEqual,
		},
		{
			// A 0 separates the kind from the values, so a kind followed by value bytes does not collide with a longer kind.
			name:      "a kind followed by a value: not confused with a longer kind",
			add1:      func(f *fingerprint) { f.add("now") },
			add2:      func(f *fingerprint) { f.add("no", int64('w')) },
			assertSum: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f1 := newFingerprint()
			tt.add1(f1)
			f2 := newFingerprint()
			tt.add2(f2)
			tt.assertSum(t, f1.sum(nil, StatusPassed), f2.sum(nil, StatusPassed))
		})
	}
}

func TestFingerprint_Sum(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		// output1 and status1, and output2 and status2, are the output and status that close each of the two fingerprints to compare.
		output1, output2 string
		status1, status2 Status
		assertSum        assert.ComparisonAssertionFunc
	}{
		{
			name:      "the same output and status: the same fingerprint",
			output1:   "PASS",
			status1:   StatusPassed,
			output2:   "PASS",
			status2:   StatusPassed,
			assertSum: assert.Equal,
		},
		{
			name:      "another output: another fingerprint",
			output1:   "PASS",
			status1:   StatusPassed,
			output2:   "FAIL",
			status2:   StatusPassed,
			assertSum: assert.NotEqual,
		},
		{
			name:      "an empty output: another fingerprint",
			output1:   "PASS",
			status1:   StatusPassed,
			output2:   "",
			status2:   StatusPassed,
			assertSum: assert.NotEqual,
		},
		{
			name:      "another status: another fingerprint",
			output1:   "PASS",
			status1:   StatusPassed,
			output2:   "PASS",
			status2:   StatusFailed,
			assertSum: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sum1 := newFingerprint().sum([]byte(tt.output1), tt.status1)
			sum2 := newFingerprint().sum([]byte(tt.output2), tt.status2)
			tt.assertSum(t, sum1, sum2)
		})
	}
}
