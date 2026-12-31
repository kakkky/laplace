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
		result testFuncResult
		want   bool
	}{
		{
			name:   "no seed failed: passed",
			result: testFuncResult{},
			want:   true,
		},
		{
			name: "a seed failed: not passed",
			result: testFuncResult{
				failedCount: 1,
			},
			want: false,
		},
		{
			name: "a seed replayed differently, though it passed: not passed",
			result: testFuncResult{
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

func TestTestFuncResult_Format(t *testing.T) {
	test := testFunc{name: "TestA", runPattern: "^TestA$"}
	// failedRes is the result of a test that failed with t.Fatal.
	failedRes := simulator.Result{
		Status: simulator.StatusFailed,
		Output: []byte("--- FAIL: TestA (0.00s)\n    a_test.go:3: boom\nFAIL\n"),
	}
	for _, tt := range []struct {
		name     string
		result   testFuncResult
		testOpts testOptions
		// wantOutput is the lines of the output.
		wantOutput []string
	}{
		{
			name: "every seed passed: nothing written",
			result: testFuncResult{
				firstOutput: []byte("=== RUN   TestA\n--- PASS: TestA (0.00s)\nPASS\n"),
			},
			testOpts: testOptions{
				count:   2,
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: nil,
		},
		{
			name: "every seed passed with -v: the output of the first seed without PASS",
			result: testFuncResult{
				firstOutput: []byte("=== RUN   TestA\n--- PASS: TestA (0.00s)\nPASS\n"),
			},
			testOpts: testOptions{
				count:   2,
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
			result: testFuncResult{
				failedCount: 1,
				failedSeed:  1,
				failedRes:   failedRes,
			},
			testOpts: testOptions{
				count:   1,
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
			result: testFuncResult{
				failedCount: 2,
				failedSeed:  2,
				failedRes:   failedRes,
			},
			testOpts: testOptions{
				count:   3,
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
			name: "-preempt call: in the command to reproduce",
			result: testFuncResult{
				failedCount: 1,
				failedSeed:  1,
				failedRes:   failedRes,
			},
			testOpts: testOptions{
				count:   1,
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
			name: "a panic: the output as it is",
			result: testFuncResult{
				failedCount: 1,
				failedSeed:  1,
				failedRes: simulator.Result{
					Status: simulator.StatusAborted,
					Output: []byte("panic: boom\n"),
				},
			},
			testOpts: testOptions{
				count:   1,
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
			result: testFuncResult{
				failedCount: 1,
				failedSeed:  1,
				failedRes: simulator.Result{
					Output: []byte("=== RUN   TestA\n"),
				},
				failedErr: errors.New("wasm trap"),
			},
			testOpts: testOptions{
				count:   1,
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
			result: testFuncResult{
				failedCount: 1,
				failedSeed:  1,
				failedRes: simulator.Result{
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
				count:      1,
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
			result: testFuncResult{
				failedCount: 1,
				failedSeed:  1,
				failedRes: simulator.Result{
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
				count:      1,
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
			result: testFuncResult{
				failedCount: 1,
				failedSeed:  1,
				failedRes: simulator.Result{
					Status: simulator.StatusStopped,
					Output: []byte("fatal error: laplace: the run did not finish within the real-time limit\n"),
				},
			},
			testOpts: testOptions{
				count:      1,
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
			result: testFuncResult{
				failedCount:           1,
				failedSeed:            1,
				failedRes:             failedRes,
				nondeterministicCount: 1,
				nondeterministicSeed:  1,
			},
			testOpts: testOptions{
				count:   1,
				preempt: newEnumFlag("sync", preemptOptions),
			},
			wantOutput: []string{
				"laplace: TestA is not deterministic: replaying seed 1 gave a different result",
				"    reproduce: LAPLACE_CHECK_DETERMINISM=1 laplace test m/a -run '^TestA$' -seed 1",
			},
		},
		{
			name: "seeds replayed differently while checking determinism: how many of the seeds",
			result: testFuncResult{
				nondeterministicCount: 1,
				nondeterministicSeed:  2,
			},
			testOpts: testOptions{
				count:            3,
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
