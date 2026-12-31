package simulator

import (
	"context"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/pkg/testhelper"
	"github.com/kakkky/laplace/internal/toolchain"
)

// TestNew checks that New returns an error for wasm that is not a test binary. The details of
// compiling are checked in TestNewWasmRuntime.
func TestNew(t *testing.T) {
	t.Parallel()
	sim, err := New(context.Background(), []byte("not wasm"), Config{})
	assert.Error(t, err)
	assert.Nil(t, sim)
}

// TestSimulator_Run checks that the Result of one run gathers how it ended, the output and the
// fingerprint. The details of running are checked in TestWasmRuntime_Run.
func TestSimulator_Run(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wasm, _ := buildTestWasm(t, []string{`func TestFail(t *testing.T) { t.Fatal("boom") }`}, toolchain.BuildOptions{})
	sim := newTestSimulator(t, wasm, Config{})
	res, err := sim.Run(ctx, RunOptions{Seed: 7})
	require.NoError(t, err)
	assert.Equal(t, StatusFailed, res.Status)
	assert.Contains(t, string(res.Output), "--- FAIL: TestFail")
	assert.NotZero(t, res.Fingerprint)
}

// TestSimulator_Run_Seed checks by Result.Fingerprint that RunOptions.Seed decides the
// run: the same Seed gives the same fingerprint however many times it runs, and
// another Seed changes the guest's randomness (the order of map iteration),
// clock (time.Now) or the order goroutines run in, and so the fingerprint.
func TestSimulator_Run_Seed(t *testing.T) {
	t.Parallel()
	const (
		mapOrderDecl = `func TestMapOrder(t *testing.T) {
			m := map[int]bool{0: true, 1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true}
			for k := range m {
				t.Log(k)
			}
		}`
		nowDecl   = `func TestNow(t *testing.T) { t.Log(time.Now()) }`
		sleepDecl = `func TestSleep(t *testing.T) { time.Sleep(time.Second) }`
		// timersDecl logs the numbers of goroutines that sleep for different
		// durations in the order they wake up. sched_next_goroutine decides the order of
		// goroutines that wake up at the same time.
		timersDecl = `func TestTimers(t *testing.T) {
			ch := make(chan int, 8)
			for i := range 8 {
				go func() {
					time.Sleep(time.Duration(i%3) * time.Millisecond)
					ch <- i
				}()
			}
			for range 8 {
				t.Log(<-ch)
			}
		}`
		// goroutineOrderDecl logs the numbers of goroutines in the order they ran.
		goroutineOrderDecl = `func TestGoroutineOrder(t *testing.T) {
			ch := make(chan int, 8)
			for i := range 8 {
				go func() { ch <- i }()
			}
			for range 8 {
				t.Log(<-ch)
			}
		}`
	)
	tests := []struct {
		name     string
		testDecl string
		seed1    uint64
		seed2    uint64
		// assertFingerprint compares Result.Fingerprint with seed1 and seed2.
		assertFingerprint assert.ComparisonAssertionFunc
	}{
		{
			name:              "map order with the same seed",
			testDecl:          mapOrderDecl,
			seed1:             7,
			seed2:             7,
			assertFingerprint: assert.Equal,
		},
		{
			name:              "map order with different seeds",
			testDecl:          mapOrderDecl,
			seed1:             7,
			seed2:             8,
			assertFingerprint: assert.NotEqual,
		},
		{
			name:              "time with the same seed",
			testDecl:          nowDecl,
			seed1:             7,
			seed2:             7,
			assertFingerprint: assert.Equal,
		},
		{
			name:              "time with different seeds",
			testDecl:          nowDecl,
			seed1:             7,
			seed2:             8,
			assertFingerprint: assert.NotEqual,
		},
		{
			name:              "sleep with the same seed",
			testDecl:          sleepDecl,
			seed1:             7,
			seed2:             7,
			assertFingerprint: assert.Equal,
		},
		{
			name:              "timers with the same seed",
			testDecl:          timersDecl,
			seed1:             7,
			seed2:             7,
			assertFingerprint: assert.Equal,
		},
		{
			name:              "timers with different seeds",
			testDecl:          timersDecl,
			seed1:             7,
			seed2:             8,
			assertFingerprint: assert.NotEqual,
		},
		{
			name:              "goroutine order with the same seed",
			testDecl:          goroutineOrderDecl,
			seed1:             7,
			seed2:             7,
			assertFingerprint: assert.Equal,
		},
		{
			name:              "goroutine order with different seeds",
			testDecl:          goroutineOrderDecl,
			seed1:             7,
			seed2:             8,
			assertFingerprint: assert.NotEqual,
		},
	}
	var decls []string
	for _, tt := range tests {
		decls = append(decls, tt.testDecl)
	}
	ctx := context.Background()
	wasm, _ := buildTestWasm(t, decls, toolchain.BuildOptions{})
	sim := newTestSimulator(t, wasm, Config{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// run runs once with seed, verbosely so that the t.Log lines are in the fingerprint.
			run := func(seed uint64) Result {
				res, err := sim.Run(ctx, RunOptions{Seed: seed, RunPattern: runPatternOf(t, tt.testDecl), Verbose: true})
				require.NoError(t, err)
				require.Equal(t, StatusPassed, res.Status)
				return res
			}

			want := run(tt.seed1)
			for range 30 {
				res := run(tt.seed2)
				tt.assertFingerprint(t, want.Fingerprint, res.Fingerprint)
			}
		})
	}
}

// TestSimulator_Run_SchedStrategy checks whether the strategy of RunOptions.Strategy finds,
// among seeds 0 to 99, a failure of a test that depends on the order goroutines run
// in. The test never fails with fifo (the order of plain Go), but random finds a
// failing seed, and running that seed again replays the same run (the same
// fingerprint).
func TestSimulator_Run_SchedStrategy(t *testing.T) {
	t.Parallel()
	const (
		// orderDecl records the order goroutines ran in and fails only when it is
		// a, b, c. They start in the order c, b, a, so running them in the order
		// they started (FIFO) gives cba and does not fail.
		orderDecl = `func TestOrder(t *testing.T) {
			var (
				mu    sync.Mutex
				order string
				wg    sync.WaitGroup
			)
			run := func(name string) {
				defer wg.Done()
				mu.Lock()
				order += name
				mu.Unlock()
			}
			wg.Add(3)
			go run("c")
			go run("b")
			go run("a")
			wg.Wait()
			if order == "abc" {
				t.Fatalf("goroutines ran in the order %s", order)
			}
		}`
	)
	tests := []struct {
		name     string
		strategy string
		testDecl string
		// wantFailed is whether the test should fail with any of seeds 0 to 99.
		wantFailed bool
	}{
		{
			name:       "fifo: goroutines run in the order a, b, c",
			strategy:   schedStrategyFIFO,
			testDecl:   orderDecl,
			wantFailed: false,
		},
		{
			name:       "random: goroutines run in the order a, b, c",
			strategy:   schedStrategyRandom,
			testDecl:   orderDecl,
			wantFailed: true,
		},
	}
	wasm, _ := buildTestWasm(t, []string{orderDecl}, toolchain.BuildOptions{})
	sim := newTestSimulator(t, wasm, Config{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assertSeedExploration(t, sim, runPatternOf(t, tt.testDecl), tt.strategy, tt.wantFailed)
		})
	}
}

// TestSimulator_Run_SchedStrategy_Preemption checks that whether a strategy finds a
// failure among seeds 0 to 99 depends on the toolchain.Preempt the test is built
// with, which decides where the strategy is asked whether to preempt. A
// check-then-act with a function call in between, but no synchronization point,
// is found only when built with PreemptCall and explored with random (fifo never
// preempts). A test calling a function with a large frame never fails with
// PreemptCall, whatever the seed.
func TestSimulator_Run_SchedStrategy_Preemption(t *testing.T) {
	t.Parallel()
	const (
		// checkThenActDecl runs two goroutines that check the balance and withdraw
		// after calling audit, and fails if both withdraw and the balance goes
		// negative. There is no synchronization point between the check and the
		// withdrawal, so the other goroutine can get in only when one is preempted
		// at the entry to audit. audit is small enough to be inlined, which would
		// leave no entry to preempt at.
		checkThenActDecl = `func TestCheckThenAct(t *testing.T) {
			balance := 100
			var wg sync.WaitGroup
			withdraw := func() {
				defer wg.Done()
				if balance >= 100 {
					audit(balance)
					balance -= 100
				}
			}
			wg.Add(2)
			go withdraw()
			go withdraw()
			wg.Wait()
			if balance < 0 {
				t.Fatalf("balance = %d", balance)
			}
		}

		var audited []int

		func audit(balance int) {
			audited = append(audited, balance)
		}`
		// largeFrameDecl calls a function with a 24KB frame from 4 goroutines.
		// With preemption at function entries, the stack check of a function with
		// a large frame overflows on stackPreempt in stackguard0 and overwrites
		// memory below the stack. With the patched compiler, no seed fails.
		largeFrameDecl = `func TestLargeFrame(t *testing.T) {
			var wg sync.WaitGroup
			for i := range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for j := range 50 {
						largeFrame(i + j)
					}
				}()
			}
			wg.Wait()
		}

		//go:noinline
		func largeFrame(n int) int {
			var a [24 << 10]byte
			for i := range a {
				a[i] = byte(n + i)
			}
			return int(a[n%len(a)])
		}`
	)
	tests := []struct {
		name     string
		strategy string
		preempt  toolchain.Preempt
		testDecl string
		// wantFailed is whether the test should fail (or abort) with any of seeds 0 to 99.
		wantFailed bool
	}{
		{
			name:       "strategy=random preempt=sync: check-then-act",
			strategy:   schedStrategyRandom,
			preempt:    toolchain.PreemptSync,
			testDecl:   checkThenActDecl,
			wantFailed: false,
		},
		{
			name:       "strategy=random preempt=call: check-then-act",
			strategy:   schedStrategyRandom,
			preempt:    toolchain.PreemptCall,
			testDecl:   checkThenActDecl,
			wantFailed: true,
		},
		{
			name:       "strategy=fifo preempt=call: check-then-act",
			strategy:   schedStrategyFIFO,
			preempt:    toolchain.PreemptCall,
			testDecl:   checkThenActDecl,
			wantFailed: false,
		},
		{
			name:       "strategy=random preempt=call: large frame",
			strategy:   schedStrategyRandom,
			preempt:    toolchain.PreemptCall,
			testDecl:   largeFrameDecl,
			wantFailed: false,
		},
	}
	// Build the declarations of the cases of each Preempt together, once.
	declsByPreempt := map[toolchain.Preempt][]string{}
	for _, tt := range tests {
		declsByPreempt[tt.preempt] = append(declsByPreempt[tt.preempt], tt.testDecl)
	}
	sims := map[toolchain.Preempt]*Simulator{}
	for preempt, decls := range declsByPreempt {
		wasm, _ := buildTestWasm(t, decls, toolchain.BuildOptions{Preempt: preempt})
		sims[preempt] = newTestSimulator(t, wasm, Config{})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assertSeedExploration(t, sims[tt.preempt], runPatternOf(t, tt.testDecl), tt.strategy, tt.wantFailed)
		})
	}
}

// TestSimulator_Run_MemProfile checks that the runtime does not crash when the memory profiler
// unwinds g0 under mcall. With many goroutines going to sleep, park_m grows the timer heap under
// mcall (on the system stack), and a sample taken there unwinds g0 past mcall. On wasm, the g
// passed to mcall is where the return PC would be, so unless unwinding stops at mcall, it crashes
// with invalid runtime symbol table. The large heap places g where its address looks like a real PC.
func TestSimulator_Run_MemProfile(t *testing.T) {
	t.Parallel()
	const memProfileDecl = `func TestSleepersWithMemProfile(t *testing.T) {
		defer func(rate int) { runtime.MemProfileRate = rate }(runtime.MemProfileRate)
		runtime.MemProfileRate = 1
		sink = make([]byte, 300<<20)
		var wg sync.WaitGroup
		for i := range 20000 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				time.Sleep(time.Duration(i) * time.Millisecond)
			}()
		}
		wg.Wait()
		sink = nil
		// The linker leaves memory profiling out of binaries that never read it.
		runtime.MemProfile(nil, false)
	}

	var sink []byte`
	wasm, _ := buildTestWasm(t, []string{memProfileDecl}, toolchain.BuildOptions{})
	sim := newTestSimulator(t, wasm, Config{})
	res, err := sim.Run(context.Background(), RunOptions{Seed: 1, RunPattern: runPatternOf(t, memProfileDecl)})
	require.NoError(t, err)
	assert.Equal(t, StatusPassed, res.Status, "output:\n%s", res.Output)
}

// assertSeedExploration runs the tests of sim that match runPattern with
// strategy and seeds 0 to 99 in order, and checks that whether some seed fails
// (or aborts) matches wantFailed. If one does, it runs the first such seed again
// and checks that the run is the same (the same status and fingerprint).
func assertSeedExploration(t *testing.T, sim *Simulator, runPattern, strategy string, wantFailed bool) {
	t.Helper()
	const seeds = 100
	ctx := context.Background()

	// failed is the run of the first failing seed, or nil if none fails.
	var (
		failed     *Result
		failedSeed uint64
	)
	for seed := range uint64(seeds) {
		res, err := sim.Run(ctx, RunOptions{Seed: seed, Strategy: strategy, RunPattern: runPattern})
		require.NoError(t, err)
		if res.Status != StatusPassed {
			failed, failedSeed = &res, seed
			break
		}
	}
	require.Equal(t, wantFailed, failed != nil)
	if failed == nil {
		return
	}

	replayed, err := sim.Run(ctx, RunOptions{Seed: failedSeed, Strategy: strategy, RunPattern: runPattern})
	require.NoError(t, err)
	assert.Equal(t, failed.Status, replayed.Status)
	assert.Equal(t, failed.Fingerprint, replayed.Fingerprint)
}

// buildTestWasm builds for wasip1, as opts says, the tests of a package with the
// test function declarations testDecls, each once however many times it is
// given. Each case runs only its own test function with runPatternOf.
func buildTestWasm(t *testing.T, testDecls []string, opts toolchain.BuildOptions) (wasm []byte, workDir string) {
	t.Helper()
	var uniqueDecls []string
	seen := map[string]bool{}
	for _, d := range testDecls {
		if !seen[d] {
			seen[d] = true
			uniqueDecls = append(uniqueDecls, d)
		}
	}
	workDir = testhelper.SetupTempModule(t, "m", map[string][]string{
		"m_test.go": append([]string{
			`package m`,
			`import (`,
			`	"os"`,
			`	"os/signal"`,
			`	"runtime"`,
			`	"sync"`,
			`	"testing"`,
			`	"time"`,
			`)`,
			`// so that it compiles if testDecl does not use these packages`,
			`var (`,
			`	_ = os.Getenv`,
			`	_ = signal.Notify`,
			`	_ = runtime.Gosched`,
			`	_ sync.Mutex`,
			`	_ = time.Now`,
			`)`,
		}, uniqueDecls...),
	})
	tc, err := toolchain.New(workDir, testhelper.CacheDir(t))
	require.NoError(t, err)
	wasm, err = tc.BuildPackageTest("m", opts)
	require.NoError(t, err)
	return wasm, workDir
}

// newTestSimulator makes a Simulator of wasm as cfg says and closes it at the
// end of the test. Parallel subtests may run it at the same time.
func newTestSimulator(t *testing.T, wasm []byte, cfg Config) *Simulator {
	t.Helper()
	ctx := context.Background()
	sim, err := New(ctx, wasm, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { sim.Close(ctx) })
	return sim
}

// testFuncNameRe matches the name of the test function at the start of a declaration.
var testFuncNameRe = regexp.MustCompile(`^func (Test\w*)\(`)

// runPatternOf returns the -test.run regexp that runs only the test function testDecl declares.
func runPatternOf(t *testing.T, testDecl string) string {
	t.Helper()
	m := testFuncNameRe.FindStringSubmatch(testDecl)
	require.NotNil(t, m, "no test function at the start of the declaration: %s", testDecl)
	return "^" + m[1] + "$"
}
