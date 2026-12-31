// Logic: the summary of running one test function with each seed. It decides whether the test
// passed and assembles output like go test.

package command

import (
	"bytes"
	"fmt"
	"time"

	"github.com/kakkky/laplace/internal/simulator"
)

// testFuncResult is the summary of running a test function with each seed.
type testFuncResult struct {
	// firstOutput is the output of the first seed. It is written with -v when all the seeds pass.
	firstOutput []byte
	// runCount is the number of seeds that ran: the seeds of the corpus and the fresh seeds.
	// corpusCount is how many of them come from the corpus, so it is part of runCount.
	runCount    int
	corpusCount int
	// failedCount is the number of seeds that failed. failedSeed, failedRes and failedErr are the
	// result of the first seed that failed, and failedErr is non-nil only when the test binary
	// stopped without an exit code. failedCorpusPath is the corpus entry that keeps the seed, or
	// "" if it is not kept.
	failedCount      int
	failedSeed       uint64
	failedRes        simulator.Result
	failedErr        error
	failedCorpusPath string
	// nondeterministicCount is the number of seeds that gave a different result when run again.
	// nondeterministicSeed is the first of them.
	nondeterministicCount int
	nondeterministicSeed  uint64
}

// newTestFuncResult makes a testFuncResult that has not run any seed yet.
func newTestFuncResult() *testFuncResult {
	return &testFuncResult{}
}

// passed reports whether all the seeds passed and gave the same result when run again.
func (r *testFuncResult) passed() bool {
	return r.failedCount == 0 && r.nondeterministicCount == 0
}

// format returns the output to write to w for running the test function test with testOpts. If
// some seeds failed, it writes the output of the first seed that failed, the number of seeds that
// failed, the command that reproduces it and the corpus entry that keeps it. If some seeds gave a
// different result when run again, it writes that the result is not determined by the seed,
// instead of the failure.
func (r *testFuncResult) format(importPath string, test testFunc, testOpts testOptions) []byte {
	var b bytes.Buffer
	// A test binary that runs to the end prints PASS or FAIL as its last
	// line. Running the tests one at a time would repeat it, so it is
	// dropped and printed once at the end of the package, as in go test.
	switch {
	case r.nondeterministicCount > 0:
		// Replaying a failing seed of a nondeterministic run may not fail the
		// same way, so only the nondeterminism is reported, not the failure.
		switch {
		case testOpts.checkDeterminism && r.runCount > 1:
			fmt.Fprintf(&b, "laplace: %s is not deterministic: replaying seed %d gave a different result (%d of %d seeds)\n", test.name, r.nondeterministicSeed, r.nondeterministicCount, r.runCount)
		default:
			fmt.Fprintf(&b, "laplace: %s is not deterministic: replaying seed %d gave a different result\n", test.name, r.nondeterministicSeed)
		}
		fmt.Fprintf(&b, "    reproduce: LAPLACE_CHECK_DETERMINISM=1 laplace test %s %s\n", importPath, testOpts.reproduceFlags(test.runPattern, r.nondeterministicSeed))
		return b.Bytes()
	case r.failedCount > 0:
		switch {
		case r.failedErr != nil:
			b.Write(r.failedRes.Output)
			// The test binary exits with a code even on failures and panics, so
			// this means wasm itself stopped (a trap or a wazero error). Report it
			// as a laplace problem, apart from the output of the test.
			fmt.Fprintf(&b, "laplace: %s stopped without an exit code: %v\n", test.name, r.failedErr)
		case r.failedRes.Status == simulator.StatusFailed:
			b.Write(bytes.TrimSuffix(r.failedRes.Output, []byte("FAIL\n")))
		case r.failedRes.Status == simulator.StatusStopped:
			b.Write(r.failedRes.Output)
			b.WriteString(stoppedReason(test.name, r.failedRes.Progress, testOpts.runTimeout))
		default:
			// A panic ends the test binary before it prints FAIL.
			b.Write(r.failedRes.Output)
		}
		switch {
		case r.corpusCount > 0:
			// The seeds of the corpus run besides the -count fresh seeds, so the number of seeds is
			// more than -count says.
			fmt.Fprintf(&b, "    seed: %d (%d of %d seeds failed, %d of the seeds from the corpus)\n", r.failedSeed, r.failedCount, r.runCount, r.corpusCount)
		case r.runCount > 1:
			fmt.Fprintf(&b, "    seed: %d (%d of %d seeds failed)\n", r.failedSeed, r.failedCount, r.runCount)
		default:
			fmt.Fprintf(&b, "    seed: %d\n", r.failedSeed)
		}
		fmt.Fprintf(&b, "    reproduce: laplace test %s %s\n", importPath, testOpts.reproduceFlags(test.runPattern, r.failedSeed))
		if r.failedCorpusPath != "" {
			fmt.Fprintf(&b, "    saved: %s\n", r.failedCorpusPath)
		}
		return b.Bytes()
	default:
		// With -v, only the output of the first seed is written, not to repeat
		// the same output for every seed.
		if testOpts.verbose {
			b.Write(bytes.TrimSuffix(r.firstOutput, []byte("PASS\n")))
		}
		return b.Bytes()
	}
}

// stoppedReason returns a line on why the run of test stopped at the time limit runTimeout,
// judging from progress, how it went before it stopped. Without progress, it does not judge.
func stoppedReason(name string, progress *simulator.Progress, runTimeout time.Duration) string {
	prefix := fmt.Sprintf("laplace: %s did not finish within %v of real time", name, runTimeout)
	if progress == nil {
		return prefix + "\n"
	}
	switch progress.Activity {
	case simulator.ActivityIdle:
		return fmt.Sprintf("%s; idle: in its last %v, %v of virtual time passed, so the goroutines were waiting and only timers kept it going (likely a deadlock)\n",
			prefix, progress.Real.Round(time.Millisecond), progress.Virtual.Round(time.Millisecond))
	case simulator.ActivityBusy:
		return fmt.Sprintf("%s; busy: in its last %v, only %v of virtual time passed, so it kept computing (slow, or spinning)\n",
			prefix, progress.Real.Round(time.Millisecond), progress.Virtual.Round(time.Millisecond))
	default:
		panic(fmt.Sprintf("unknown activity %d", progress.Activity))
	}
}
