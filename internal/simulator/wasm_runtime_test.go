package simulator

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/toolchain"
)

func TestNewWasmRuntime(t *testing.T) {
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
			runtime, err := newWasmRuntime(ctx, tt.wasm, "", "", newABI())
			if tt.wantErr {
				assert.Error(t, err)
				assert.Nil(t, runtime)
				return
			}
			require.NoError(t, err)
			assert.NoError(t, runtime.close(ctx))
		})
	}
}

// TestNewWasmRuntime_Cache runs twice with the same cache directory. The first run
// writes the compiled module to the empty cache, and the second only reads it,
// without writing it again, and behaves the same.
func TestNewWasmRuntime_Cache(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wasm, _ := buildTestWasm(t, []string{"func TestPass(t *testing.T) {}"}, toolchain.BuildOptions{})
	cacheDir := t.TempDir()
	// run makes a wasmRuntime with cacheDir, runs it once and closes it.
	run := func() {
		runtime, err := newWasmRuntime(ctx, wasm, cacheDir, "", newABI())
		require.NoError(t, err)
		w := newSimulatedWorld(worldOptions{})
		status, err := runtime.run(ctx, w, RunOptions{})
		require.NoError(t, err)
		require.NoError(t, runtime.close(ctx))
		assert.Equal(t, StatusPassed, status)
		assert.Contains(t, w.out.String(), "PASS")
	}

	require.Empty(t, cacheFiles(t, cacheDir), "the cache is empty before the first run")
	run()
	written := cacheFiles(t, cacheDir)
	assert.NotEmpty(t, written, "the first run writes the cache")
	run()
	assert.Equal(t, written, cacheFiles(t, cacheDir), "the second run reads the cache without writing it again")
}

// TestWasmRuntime_Run runs test binaries on wazero and checks that the exit code, the arguments,
// the working directory and the clock work connected to the simulated world.
func TestWasmRuntime_Run(t *testing.T) {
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
	runtime := newTestWasmRuntime(t, wasm, "", workDir)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := tt.opts
			opts.RunPattern = runPatternOf(t, tt.testDecl)
			w := newSimulatedWorld(worldOptions{})
			status, err := runtime.run(ctx, w, opts)
			require.NoError(t, err)
			assert.Equal(t, tt.wantStatus, status)
			for _, want := range tt.wantOutput {
				assert.Contains(t, w.out.String(), want)
			}
		})
	}
}

// TestWasmRuntime_Run_HostEnv checks that the guest sees the environment variables of
// the host. It is apart from the parallel tests because t.Setenv changes the
// environment of the whole process.
func TestWasmRuntime_Run_HostEnv(t *testing.T) {
	t.Setenv("LAPLACE_TEST_ENV", "from host")
	ctx := context.Background()
	wasm, _ := buildTestWasm(t, []string{`func TestEnv(t *testing.T) { t.Log(os.Getenv("LAPLACE_TEST_ENV")) }`}, toolchain.BuildOptions{})
	runtime := newTestWasmRuntime(t, wasm, "", "")
	w := newSimulatedWorld(worldOptions{})
	status, err := runtime.run(ctx, w, RunOptions{Verbose: true})
	require.NoError(t, err)
	assert.Equal(t, StatusPassed, status)
	assert.Contains(t, w.out.String(), "from host")
}

// TestWasmRuntime_Run_ABI checks that calls from the guest to the functions of the laplace ABI
// reach the scheduler of the simulated world, by how many times the scheduler made that decision.
func TestWasmRuntime_Run_ABI(t *testing.T) {
	t.Parallel()
	// goroutinesDecl starts a goroutine, calls a function and then waits.
	const goroutinesDecl = `func TestGoroutines(t *testing.T) {
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				work()
			}()
		}
		wg.Wait()
	}

	func work() {}`
	for _, tt := range []struct {
		name string
		// build is the build setting that makes the guest call that function of the ABI.
		build toolchain.BuildOptions
		// decided is how many times the scheduler made a decision in answer to that function of the ABI.
		decided func(s *sched) int64
	}{
		{
			name:    "sched_next_goroutine: answered by the scheduler",
			build:   toolchain.BuildOptions{},
			decided: func(s *sched) int64 { return s.nextGoroutineDecided },
		},
		{
			name:    "sched_next_preempt_call: answered by the scheduler",
			build:   toolchain.BuildOptions{Preempt: toolchain.PreemptCall},
			decided: func(s *sched) int64 { return s.nextPreemptCallDecided },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			wasm, _ := buildTestWasm(t, []string{goroutinesDecl}, tt.build)
			runtime := newTestWasmRuntime(t, wasm, "", "")
			w := newSimulatedWorld(worldOptions{seed: 7})
			status, err := runtime.run(ctx, w, RunOptions{})
			require.NoError(t, err)
			require.Equal(t, StatusPassed, status)
			assert.Positive(t, tt.decided(w.sched))
		})
	}
}

// newTestWasmRuntime makes a wasmRuntime from wasm and closes it at the end of the test. It may be
// run from parallel subtests at the same time.
func newTestWasmRuntime(t *testing.T, wasm []byte, cacheDir, workDir string) *wasmRuntime {
	t.Helper()
	ctx := context.Background()
	runtime, err := newWasmRuntime(ctx, wasm, cacheDir, workDir, newABI())
	require.NoError(t, err)
	t.Cleanup(func() { runtime.close(ctx) })
	return runtime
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
