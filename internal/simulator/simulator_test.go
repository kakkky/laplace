package simulator

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/pkg/testhelper"
	"github.com/kakkky/laplace/internal/toolchain"
)

func TestNew(t *testing.T) {
	t.Parallel()
	wasm, _ := buildTestWasm(t, []string{"func TestPass(t *testing.T) {}"}, toolchain.BuildOptions{})
	for _, tt := range []struct {
		name    string
		wasm    []byte
		wantErr bool
	}{
		{
			name:    "a test binary: compiled",
			wasm:    wasm,
			wantErr: false,
		},
		{
			name:    "not wasm: an error",
			wasm:    []byte("not wasm"),
			wantErr: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			sim, err := New(ctx, tt.wasm, Config{})
			if tt.wantErr {
				assert.Error(t, err)
				assert.Nil(t, sim)
				return
			}
			require.NoError(t, err)
			assert.NoError(t, sim.Close(ctx))
		})
	}
}

func TestSimulator_Run(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		testDecl   string
		opts       RunOptions
		wantStatus Status
		wantOutput []string
	}{
		{
			name:       "work dir",
			testDecl:   `func TestWorkDir(t *testing.T) { b, _ := os.ReadFile("go.mod"); t.Log(string(b)) }`,
			opts:       RunOptions{Verbose: true},
			wantStatus: StatusPassed,
			wantOutput: []string{"module m"},
		},
		{
			name:       "fail",
			testDecl:   `func TestFail(t *testing.T) { t.Fatal("boom") }`,
			wantStatus: StatusFailed,
			wantOutput: []string{"--- FAIL: TestFail", "boom", "FAIL"},
		},
		{
			name:       "panic",
			testDecl:   `func TestPanic(t *testing.T) { panic("boom") }`,
			wantStatus: StatusAborted,
			wantOutput: []string{"panic: boom"},
		},
		{
			name:       "args",
			testDecl:   "func TestPass(t *testing.T) {}",
			opts:       RunOptions{Verbose: true},
			wantStatus: StatusPassed,
			wantOutput: []string{"=== RUN   TestPass", "--- PASS: TestPass", "PASS"},
		},
		{
			name: "sleep",
			testDecl: `func TestSleep(t *testing.T) {
				start := time.Now()
				time.Sleep(24 * time.Hour)
				if d := time.Since(start); d < 24*time.Hour {
					t.Fatal("monotonic clock advanced", d)
				}
				if d := time.Now().Round(0).Sub(start.Round(0)); d < 24*time.Hour {
					t.Fatal("wall clock advanced", d)
				}
			}`,
			wantStatus: StatusPassed,
		},
		{
			name: "poll until deadline",
			testDecl: `func TestPollUntilDeadline(t *testing.T) {
				deadline := time.Now().Add(time.Second)
				for time.Now().Before(deadline) {
				}
			}`,
			wantStatus: StatusPassed,
		},
		{
			name: "spin on Gosched while sleeping",
			testDecl: `func TestSpinOnGosched(t *testing.T) {
				done := make(chan struct{})
				go func() {
					time.Sleep(time.Second)
					close(done)
				}()
				for {
					select {
					case <-done:
						return
					default:
						runtime.Gosched()
					}
				}
			}`,
			wantStatus: StatusPassed,
		},
		{
			// After signal.Notify, the runtime on wasip1 waits for signals by
			// spinning on sched_yield instead of sleeping in poll_oneoff. Unless
			// the clock advances on reads or on sched_yield, the timer never
			// fires and the test hangs.
			name: "wait for a signal until a timer fires",
			testDecl: `func TestWaitForSignal(t *testing.T) {
				c := make(chan os.Signal, 1)
				signal.Notify(c, os.Interrupt)
				select {
				case <-c:
					t.Fatal("got a signal")
				case <-time.After(time.Second):
				}
			}`,
			wantStatus: StatusPassed,
		},
	}
	var decls []string
	for _, tt := range tests {
		decls = append(decls, tt.testDecl)
	}
	ctx := context.Background()
	wasm, workDir := buildTestWasm(t, decls, toolchain.BuildOptions{})
	sim := newTestSimulator(t, wasm, Config{WorkDir: workDir})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := tt.opts
			opts.RunPattern = runPatternOf(t, tt.testDecl)
			res, err := sim.Run(ctx, opts)
			require.NoError(t, err)
			assert.Equal(t, tt.wantStatus, res.Status)
			for _, want := range tt.wantOutput {
				assert.Contains(t, string(res.Output), want)
			}
		})
	}
}

// TestSimulator_Run_HostEnv checks that the guest sees the environment variables of
// the host. It is apart from the parallel tests because t.Setenv changes the
// environment of the whole process.
func TestSimulator_Run_HostEnv(t *testing.T) {
	t.Setenv("LAPLACE_TEST_ENV", "from host")
	ctx := context.Background()
	wasm, _ := buildTestWasm(t, []string{`func TestEnv(t *testing.T) { t.Log(os.Getenv("LAPLACE_TEST_ENV")) }`}, toolchain.BuildOptions{})
	sim := newTestSimulator(t, wasm, Config{})
	res, err := sim.Run(ctx, RunOptions{Verbose: true})
	require.NoError(t, err)
	assert.Equal(t, StatusPassed, res.Status)
	assert.Contains(t, string(res.Output), "from host")
}

// TestSimulator_Run_Cache runs twice with the same cache directory. The first run
// writes the compiled module to the empty cache, and the second only reads it,
// without writing it again, and behaves the same.
func TestSimulator_Run_Cache(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wasm, _ := buildTestWasm(t, []string{"func TestPass(t *testing.T) {}"}, toolchain.BuildOptions{})
	cacheDir := t.TempDir()
	// run makes a Simulator with cacheDir, runs it once and closes it.
	run := func() {
		sim, err := New(ctx, wasm, Config{CacheDir: cacheDir})
		require.NoError(t, err)
		res, err := sim.Run(ctx, RunOptions{})
		require.NoError(t, err)
		require.NoError(t, sim.Close(ctx))
		assert.Equal(t, StatusPassed, res.Status)
		assert.Contains(t, string(res.Output), "PASS")
	}

	require.Empty(t, cacheFiles(t, cacheDir), "the cache is empty before the first run")
	run()
	written := cacheFiles(t, cacheDir)
	assert.NotEmpty(t, written, "the first run writes the cache")
	run()
	assert.Equal(t, written, cacheFiles(t, cacheDir), "the second run reads the cache without writing it again")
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
	tc, err := toolchain.New(workDir)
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

// cacheFiles maps the relative path of each file under dir to its size and modification time.
func cacheFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[rel] = fmt.Sprintf("%d %s", info.Size(), info.ModTime().Format(time.RFC3339Nano))
		return nil
	})
	require.NoError(t, err)
	return files
}
