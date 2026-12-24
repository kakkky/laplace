package simulator

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/pkg/testhelper"
	"github.com/kakkky/laplace/internal/toolchain"
)

func TestRun(t *testing.T) {
	for _, tt := range []struct {
		name       string
		testDecl   string
		opts       RunOptions
		env        map[string]string // environment variables set in the host process
		wantStatus Status
		wantOutput []string
	}{
		{
			name:       "pass",
			testDecl:   "func TestA(t *testing.T) {}",
			wantStatus: StatusPassed,
			wantOutput: []string{"PASS"},
		},
		{
			name:       "work dir",
			testDecl:   `func TestA(t *testing.T) { b, _ := os.ReadFile("go.mod"); t.Log(string(b)) }`,
			opts:       RunOptions{Verbose: true},
			wantStatus: StatusPassed,
			wantOutput: []string{"module m"},
		},
		{
			name:       "env",
			testDecl:   `func TestA(t *testing.T) { t.Log(os.Getenv("LAPLACE_TEST_ENV")) }`,
			opts:       RunOptions{Verbose: true},
			env:        map[string]string{"LAPLACE_TEST_ENV": "from host"},
			wantStatus: StatusPassed,
			wantOutput: []string{"from host"},
		},
		{
			name:       "fail",
			testDecl:   `func TestA(t *testing.T) { t.Fatal("boom") }`,
			wantStatus: StatusFailed,
			wantOutput: []string{"--- FAIL: TestA", "boom", "FAIL"},
		},
		{
			name:       "panic",
			testDecl:   `func TestA(t *testing.T) { panic("boom") }`,
			wantStatus: StatusAborted,
			wantOutput: []string{"panic: boom"},
		},
		{
			name:       "args",
			testDecl:   "func TestA(t *testing.T) {}",
			opts:       RunOptions{Verbose: true},
			wantStatus: StatusPassed,
			wantOutput: []string{"=== RUN   TestA", "--- PASS: TestA", "PASS"},
		},
		{
			name: "sleep",
			testDecl: `func TestA(t *testing.T) {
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
			testDecl: `func TestA(t *testing.T) {
				deadline := time.Now().Add(time.Second)
				for time.Now().Before(deadline) {
				}
			}`,
			wantStatus: StatusPassed,
		},
		{
			name: "spin on Gosched while sleeping",
			testDecl: `func TestA(t *testing.T) {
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
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			ctx := context.Background()
			wasm, workDir := buildTestWasm(t, tt.testDecl)
			sim, err := New(ctx, wasm, Config{WorkDir: workDir})
			require.NoError(t, err)
			t.Cleanup(func() { sim.Close(ctx) })

			res, err := sim.Run(ctx, tt.opts)
			require.NoError(t, err)
			assert.Equal(t, tt.wantStatus, res.Status)
			for _, want := range tt.wantOutput {
				assert.Contains(t, string(res.Output), want)
			}
		})
	}
}

// TestRun_WithCache runs twice with the same cache directory: the first run
// writes the cache, and the second reads it and must behave the same.
func TestRun_WithCache(t *testing.T) {
	for _, tt := range []struct {
		name       string
		testDecl   string
		wantStatus Status
		wantOutput []string
	}{
		{
			name:       "pass",
			testDecl:   "func TestA(t *testing.T) {}",
			wantStatus: StatusPassed,
			wantOutput: []string{"PASS"},
		},
		{
			name:       "fail",
			testDecl:   `func TestA(t *testing.T) { t.Fatal("boom") }`,
			wantStatus: StatusFailed,
			wantOutput: []string{"--- FAIL: TestA", "boom"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			wasm, _ := buildTestWasm(t, tt.testDecl)
			cacheDir := t.TempDir()
			for range 2 {
				sim, err := New(ctx, wasm, Config{CacheDir: cacheDir})
				require.NoError(t, err)
				res, err := sim.Run(ctx, RunOptions{})
				require.NoError(t, err)
				require.NoError(t, sim.Close(ctx))

				assert.Equal(t, tt.wantStatus, res.Status)
				for _, want := range tt.wantOutput {
					assert.Contains(t, string(res.Output), want)
				}
				entries, err := os.ReadDir(cacheDir)
				require.NoError(t, err)
				assert.NotEmpty(t, entries)
			}
		})
	}
}

// TestRun_WithSeed checks, by the order of map iteration and time.Now, that
// RunOptions.Seed decides the guest's randomness and clock: the same Seed gives
// the same however many times it runs, and another Seed changes it.
func TestRun_WithSeed(t *testing.T) {
	const (
		mapOrderDecl = `func TestA(t *testing.T) {
			m := map[int]bool{0: true, 1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true}
			for k := range m {
				t.Log(k)
			}
		}`
		nowDecl = `func TestA(t *testing.T) { t.Log(time.Now()) }`
	)
	for _, tt := range []struct {
		name     string
		testDecl string
		seed1    uint64
		seed2    uint64
		// assertLogs compares what TestA logged with seed1 and seed2.
		assertLogs assert.ComparisonAssertionFunc
	}{
		{
			name:       "map order with the same seed",
			testDecl:   mapOrderDecl,
			seed1:      7,
			seed2:      7,
			assertLogs: assert.Equal,
		},
		{
			name:       "map order with different seeds",
			testDecl:   mapOrderDecl,
			seed1:      7,
			seed2:      8,
			assertLogs: assert.NotEqual,
		},
		{
			name:       "time with the same seed",
			testDecl:   nowDecl,
			seed1:      7,
			seed2:      7,
			assertLogs: assert.Equal,
		},
		{
			name:       "time with different seeds",
			testDecl:   nowDecl,
			seed1:      7,
			seed2:      8,
			assertLogs: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			wasm, _ := buildTestWasm(t, tt.testDecl)
			sim, err := New(ctx, wasm, Config{})
			require.NoError(t, err)
			t.Cleanup(func() { sim.Close(ctx) })

			// logs runs once with seed and returns the lines TestA logged.
			logs := func(seed uint64) string {
				res, err := sim.Run(ctx, RunOptions{Seed: seed, Verbose: true})
				require.NoError(t, err)
				require.Equal(t, StatusPassed, res.Status)
				// Keep only the t.Log lines, not to compare the elapsed time in --- PASS: TestA (0.00s).
				var logs []string
				for line := range strings.Lines(string(res.Output)) {
					if strings.Contains(line, "m_test.go") {
						logs = append(logs, line)
					}
				}
				require.NotEmpty(t, logs)
				return strings.Join(logs, "")
			}

			want := logs(tt.seed1)
			for range 30 {
				tt.assertLogs(t, want, logs(tt.seed2))
			}
		})
	}
}

// buildTestWasm builds for wasip1 the tests of a package with the single test
// function declaration testDecl.
func buildTestWasm(t *testing.T, testDecl string) (wasm []byte, workDir string) {
	t.Helper()
	workDir = testhelper.SetupTempModule(t, "m", map[string][]string{
		"m_test.go": {
			`package m`,
			`import (`,
			`	"os"`,
			`	"runtime"`,
			`	"testing"`,
			`	"time"`,
			`)`,
			`// so that it compiles if testDecl does not use these packages`,
			`var (`,
			`	_ = os.Getenv`,
			`	_ = runtime.Gosched`,
			`	_ = time.Now`,
			`)`,
			testDecl,
		},
	})
	tc, err := toolchain.New(workDir)
	require.NoError(t, err)
	wasm, err = tc.BuildPackageTest("m")
	require.NoError(t, err)
	return wasm, workDir
}
