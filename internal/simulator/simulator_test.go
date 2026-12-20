package simulator

import (
	"context"
	"os"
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
		flags      TestFlags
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
			flags:      TestFlags{Verbose: true},
			wantStatus: StatusPassed,
			wantOutput: []string{"module m"},
		},
		{
			name:       "env",
			testDecl:   `func TestA(t *testing.T) { t.Log(os.Getenv("LAPLACE_TEST_ENV")) }`,
			flags:      TestFlags{Verbose: true},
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
			flags:      TestFlags{Verbose: true},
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

			res, err := sim.Run(ctx, tt.flags)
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
				res, err := sim.Run(ctx, TestFlags{})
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
