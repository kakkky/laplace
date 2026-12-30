// Logic: makes a fingerprint from the decisions and the result of a run.

package simulator

import (
	"encoding/binary"
	"hash"
	"hash/fnv"
)

// fingerprint is the fingerprint of one run: it hashes the final states of the
// parts of the world and the result of the run (its output and status). Runs with
// the same seed have the same fingerprint; different ones mean that something the
// seed does not decide got into the run.
type fingerprint struct {
	hash hash.Hash64
}

func newFingerprint() *fingerprint {
	return &fingerprint{hash: fnv.New64a()}
}

// add adds the values args of the kind kind to the fingerprint.
func (f *fingerprint) add(kind string, args ...int64) {
	b := append([]byte(kind), 0)
	for _, a := range args {
		b = binary.LittleEndian.AppendUint64(b, uint64(a))
	}
	f.hash.Write(b)
}

// sum returns the fingerprint of the values added so far and the result of the run (its output and status).
func (f *fingerprint) sum(output []byte, status Status) uint64 {
	f.add("output", int64(len(output)))
	f.hash.Write(output)
	f.add("status", int64(status))
	return f.hash.Sum64()
}
