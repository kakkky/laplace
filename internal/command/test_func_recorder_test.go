package command

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/kakkky/laplace/internal/simulator"
)

func TestTestFuncResult_Passed(t *testing.T) {
	for _, tt := range []struct {
		name   string
		result testFuncRecorder
		want   bool
	}{
		{
			name:   "no seed failed: passed",
			result: testFuncRecorder{},
			want:   true,
		},
		{
			name: "a seed failed: not passed",
			result: testFuncRecorder{
				failedCount: 1,
			},
			want: false,
		},
		{
			name: "a seed replayed differently, though it passed: not passed",
			result: testFuncRecorder{
				nondeterministicCount: 1,
			},
			want: false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.result.passed())
		})
	}
}

// TestTestFuncRecorder_Record checks that the first recorded failure becomes the representative of
// the failures, and that the output of the first recorded seed is kept in firstPassedOutput only
// when that seed passed. The caller decides the order, so the order of the record calls is the
// order of the seeds.
func TestTestFuncRecorder_Record(t *testing.T) {
	// The outputs differ per seed, so a value overwritten by a later record is told apart.
	fail103 := simulator.Result{Status: simulator.StatusFailed, Output: []byte("FAIL 103\n")}
	trap101 := simulator.Result{Status: simulator.StatusPassed, Output: []byte("TRAP 101\n")}
	pass100 := simulator.Result{Status: simulator.StatusPassed, Output: []byte("PASS 100\n")}
	fail102 := simulator.Result{Status: simulator.StatusFailed, Output: []byte("FAIL 102\n")}
	trapErr := errors.New("trap")

	type record struct {
		seed uint64
		res  simulator.Result
		err  error
	}
	for _, tt := range []struct {
		name    string
		records []record
		want    testFuncRecorder
	}{
		{
			name: "the first record failing is the representative, and later failures do not overwrite it",
			records: []record{
				{103, fail103, nil},
				{100, pass100, nil},
				{102, fail102, nil},
			},
			want: testFuncRecorder{
				ranCount:        3,
				failedCount:     2,
				firstFailedSeed: 103,
				firstFailedRes:  fail103,
				firstFailedErr:  nil,
			},
		},
		{
			name: "a trap first: the error without an exit code is kept as the representative",
			records: []record{
				{101, trap101, trapErr},
				{102, fail102, nil},
			},
			want: testFuncRecorder{
				ranCount:        2,
				failedCount:     2,
				firstFailedSeed: 101,
				firstFailedRes:  trap101,
				firstFailedErr:  trapErr,
			},
		},
		{
			name: "the first record passing: its output is kept, a later failure is the representative",
			records: []record{
				{100, pass100, nil},
				{101, pass100, nil},
				{102, fail102, nil},
			},
			want: testFuncRecorder{
				firstPassedOutput: []byte("PASS 100\n"),
				ranCount:          3,
				failedCount:       1,
				firstFailedSeed:   102,
				firstFailedRes:    fail102,
				firstFailedErr:    nil,
			},
		},
		{
			name: "all passing: only firstPassedOutput is kept",
			records: []record{
				{100, pass100, nil},
				{101, pass100, nil},
			},
			want: testFuncRecorder{
				firstPassedOutput: []byte("PASS 100\n"),
				ranCount:          2,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newTestFuncRecorder()
			for _, rec := range tt.records {
				r.record(rec.seed, rec.res, rec.err)
			}
			assert.Equal(t, &tt.want, r)
		})
	}
}

// TestTestFuncRecorder_RecordNondeterministic checks that the first recorded seed becomes the
// representative of the nondeterministic ones.
func TestTestFuncRecorder_RecordNondeterministic(t *testing.T) {
	r := newTestFuncRecorder()
	r.recordNondeterministic(105)
	r.recordNondeterministic(102)
	r.recordNondeterministic(104)

	assert.Equal(t, &testFuncRecorder{
		nondeterministicCount:     3,
		firstNondeterministicSeed: 105,
	}, r)
}

func TestTestFuncResult_Format(t *testing.T) {
	test := testFunc{name: "TestA", runPattern: "^TestA$"}
	// firstFailedRes is the result of a test that failed with t.Fatal.
	firstFailedRes := simulator.Result{
		Status: simulator.StatusFailed,
		Output: []byte("--- FAIL: TestA (0.00s)\n    a_test.go:3: boom\nFAIL\n"),
	}
	for _, tt := range []struct {
		name     string
		result   testFuncRecorder
		testOpts testOptions
		// wantOutput is the lines of the output.
		wantOutput []string
	}{
		{
			name: "every seed passed: nothing written",
			result: testFuncRecorder{
				ranCount:          2,
				firstPassedOutput: []byte("=== RUN   TestA\n--- PASS: TestA (0.00s)\nPASS\n"),
			},
			testOpts: testOptions{
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: nil,
		},
		{
			name: "every seed passed with -v: the output of the first seed without PASS",
			result: testFuncRecorder{
				ranCount:          2,
				firstPassedOutput: []byte("=== RUN   TestA\n--- PASS: TestA (0.00s)\nPASS\n"),
			},
			testOpts: testOptions{
				verbose: true,
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"=== RUN   TestA",
				"--- PASS: TestA (0.00s)",
			},
		},
		{
			name: "a seed failed: the output without FAIL, the seed and how to reproduce it",
			result: testFuncRecorder{
				ranCount:        1,
				failedCount:     1,
				firstFailedSeed: 1,
				firstFailedRes:  firstFailedRes,
			},
			testOpts: testOptions{
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"--- FAIL: TestA (0.00s)",
				"    a_test.go:3: boom",
				"    seed: 1",
				"    reproduce: laplace test m/a -run '^TestA$' -seed 1",
			},
		},
		{
			name: "some of several seeds failed: the first of them and how many failed",
			result: testFuncRecorder{
				ranCount:        3,
				failedCount:     2,
				firstFailedSeed: 2,
				firstFailedRes:  firstFailedRes,
			},
			testOpts: testOptions{
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"--- FAIL: TestA (0.00s)",
				"    a_test.go:3: boom",
				"    seed: 2 (2 of 3 seeds failed)",
				"    reproduce: laplace test m/a -run '^TestA$' -seed 2",
			},
		},
		{
			name: "a seed failed with -preempt call: the flag in the command to reproduce",
			result: testFuncRecorder{
				ranCount:        1,
				failedCount:     1,
				firstFailedSeed: 1,
				firstFailedRes:  firstFailedRes,
			},
			testOpts: testOptions{
				preempt: newEnumFlag("call", preemptOptions),
			},
			wantOutput: []string{
				"--- FAIL: TestA (0.00s)",
				"    a_test.go:3: boom",
				"    seed: 1",
				"    reproduce: laplace test m/a -run '^TestA$' -seed 1 -preempt call",
			},
		},
		{
			name: "seeds of the corpus ran: how many of the seeds came from it, and the corpus file",
			result: testFuncRecorder{
				ranCount:         2,
				corpusCount:      1,
				failedCount:      1,
				firstFailedSeed:  7,
				firstFailedRes:   firstFailedRes,
				failedCorpusPath: "testdata/laplace/TestA.json",
			},
			testOpts: testOptions{
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"--- FAIL: TestA (0.00s)",
				"    a_test.go:3: boom",
				"    seed: 7 (1 of 2 seeds failed, 1 of the seeds from the corpus)",
				"    reproduce: laplace test m/a -run '^TestA$' -seed 7",
				"    saved: testdata/laplace/TestA.json",
			},
		},
		{
			name: "a panic: the output as it is",
			result: testFuncRecorder{
				ranCount:        1,
				failedCount:     1,
				firstFailedSeed: 1,
				firstFailedRes: simulator.Result{
					Status: simulator.StatusAborted,
					Output: []byte("panic: boom\n"),
				},
			},
			testOpts: testOptions{
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"panic: boom",
				"    seed: 1",
				"    reproduce: laplace test m/a -run '^TestA$' -seed 1",
			},
		},
		{
			name: "stopped without an exit code: reported as a laplace problem",
			result: testFuncRecorder{
				ranCount:        1,
				failedCount:     1,
				firstFailedSeed: 1,
				firstFailedRes: simulator.Result{
					Output: []byte("=== RUN   TestA\n"),
				},
				firstFailedErr: errors.New("wasm trap"),
			},
			testOpts: testOptions{
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"=== RUN   TestA",
				"laplace: TestA stopped without an exit code: wasm trap",
				"    seed: 1",
				"    reproduce: laplace test m/a -run '^TestA$' -seed 1",
			},
		},
		{
			name: "stopped while idle: the goroutines and that it was idle",
			result: testFuncRecorder{
				ranCount:        1,
				failedCount:     1,
				firstFailedSeed: 1,
				firstFailedRes: simulator.Result{
					Status: simulator.StatusStopped,
					Output: []byte("fatal error: laplace: the run did not finish within the real-time limit\n\ngoroutine 7 [sync.Mutex.Lock]:\n"),
					Progress: &simulator.Progress{
						Real:     time.Second,
						Virtual:  time.Hour,
						Activity: simulator.ActivityIdle,
					},
				},
			},
			testOpts: testOptions{
				runTimeout: 2 * time.Second,
				preempt:    newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"fatal error: laplace: the run did not finish within the real-time limit",
				"",
				"goroutine 7 [sync.Mutex.Lock]:",
				"laplace: TestA did not finish within 2s of real time; idle: in its last 1s, 1h0m0s of virtual time passed, so the goroutines were waiting and only timers kept it going (likely a deadlock)",
				"    seed: 1",
				"    reproduce: laplace test m/a -run '^TestA$' -seed 1",
			},
		},
		{
			name: "stopped while busy: the goroutines and that it was busy",
			result: testFuncRecorder{
				ranCount:        1,
				failedCount:     1,
				firstFailedSeed: 1,
				firstFailedRes: simulator.Result{
					Status: simulator.StatusStopped,
					Output: []byte("fatal error: laplace: the run did not finish within the real-time limit\n"),
					Progress: &simulator.Progress{
						Real:     time.Second,
						Virtual:  time.Millisecond,
						Activity: simulator.ActivityBusy,
					},
				},
			},
			testOpts: testOptions{
				runTimeout: 2 * time.Second,
				preempt:    newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"fatal error: laplace: the run did not finish within the real-time limit",
				"laplace: TestA did not finish within 2s of real time; busy: in its last 1s, only 1ms of virtual time passed, so it kept computing (slow, or spinning)",
				"    seed: 1",
				"    reproduce: laplace test m/a -run '^TestA$' -seed 1",
			},
		},
		{
			name: "stopped without the progress: only that it did not finish in time",
			result: testFuncRecorder{
				ranCount:        1,
				failedCount:     1,
				firstFailedSeed: 1,
				firstFailedRes: simulator.Result{
					Status: simulator.StatusStopped,
					Output: []byte("fatal error: laplace: the run did not finish within the real-time limit\n"),
				},
			},
			testOpts: testOptions{
				runTimeout: 2 * time.Second,
				preempt:    newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"fatal error: laplace: the run did not finish within the real-time limit",
				"laplace: TestA did not finish within 2s of real time",
				"    seed: 1",
				"    reproduce: laplace test m/a -run '^TestA$' -seed 1",
			},
		},
		{
			name: "a failing seed replayed differently: the nondeterminism, not the failure",
			result: testFuncRecorder{
				ranCount:                  1,
				failedCount:               1,
				firstFailedSeed:           1,
				firstFailedRes:            firstFailedRes,
				nondeterministicCount:     1,
				firstNondeterministicSeed: 1,
			},
			testOpts: testOptions{
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"laplace: TestA is not deterministic: replaying seed 1 gave a different result",
				"    reproduce: LAPLACE_CHECK_DETERMINISM=1 laplace test m/a -run '^TestA$' -seed 1",
			},
		},
		{
			name: "seeds replayed differently while checking determinism: how many of the seeds",
			result: testFuncRecorder{
				ranCount:                  3,
				nondeterministicCount:     1,
				firstNondeterministicSeed: 2,
			},
			testOpts: testOptions{
				checkDeterminism: true,
				preempt:          newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"laplace: TestA is not deterministic: replaying seed 2 gave a different result (1 of 3 seeds)",
				"    reproduce: LAPLACE_CHECK_DETERMINISM=1 laplace test m/a -run '^TestA$' -seed 2",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := tt.result.format("m/a", test, tt.testOpts)
			var want string
			if len(tt.wantOutput) > 0 {
				want = strings.Join(tt.wantOutput, "\n") + "\n"
			}
			assert.Equal(t, want, string(out))
		})
	}
}
