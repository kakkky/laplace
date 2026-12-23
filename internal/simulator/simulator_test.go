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

// TestRun_WithSeed checks, by the order of map iteration, that RunOptions.Seed
// decides the guest's randomness: the same Seed gives the same order however
// many times it runs, and another Seed changes it.
func TestRun_WithSeed(t *testing.T) {
	ctx := context.Background()
	wasm, _ := buildTestWasm(t, `func TestA(t *testing.T) {
		m := map[int]bool{0: true, 1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true}
		for k := range m {
			t.Log(k)
		}
	}`)
	sim, err := New(ctx, wasm, Config{})
	require.NoError(t, err)
	t.Cleanup(func() { sim.Close(ctx) })

	// order runs once with seed and returns the order of map iteration TestA logged.
	order := func(t *testing.T, seed uint64) string {
		t.Helper()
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
		require.Len(t, logs, 8)
		return strings.Join(logs, "")
	}

	for _, tt := range []struct {
		name  string
		seed1 uint64
		seed2 uint64
		// assertOrder compares the orders of map iteration with seed1 and seed2.
		assertOrder assert.ComparisonAssertionFunc
	}{
		{
			name:        "same seed",
			seed1:       7,
			seed2:       7,
			assertOrder: assert.Equal,
		},
		{
			name:        "different seeds",
			seed1:       7,
			seed2:       8,
			assertOrder: assert.NotEqual,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := order(t, tt.seed1)
			for range 30 {
				tt.assertOrder(t, want, order(t, tt.seed2))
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
			`	"testing"`,
			`)`,
			`var _ = os.Getenv // so that it compiles if testDecl does not use os`,
			testDecl,
		},
	})
	tc, err := toolchain.New(workDir)
	require.NoError(t, err)
	wasm, err = tc.BuildPackageTest("m")
	require.NoError(t, err)
	return wasm, workDir
}
