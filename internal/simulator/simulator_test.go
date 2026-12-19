package simulator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/testhelper"
	"github.com/kakkky/laplace/internal/toolchain"
)

func TestRun(t *testing.T) {
	for _, tt := range []struct {
		name       string
		testDecl   string
		args       []string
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
			args:       []string{"-test.v"},
			wantStatus: StatusPassed,
			wantOutput: []string{"=== RUN   TestA", "--- PASS: TestA", "PASS"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			sim, err := New(ctx, buildTestWasm(t, tt.testDecl))
			require.NoError(t, err)
			t.Cleanup(func() { sim.Close(ctx) })

			res, err := sim.Run(ctx, tt.args)
			require.NoError(t, err)
			assert.Equal(t, tt.wantStatus, res.Status)
			for _, want := range tt.wantOutput {
				assert.Contains(t, string(res.Output), want)
			}
		})
	}
}

// buildTestWasm builds for wasip1 the tests of a package with the single test
// function declaration testDecl.
func buildTestWasm(t *testing.T, testDecl string) []byte {
	t.Helper()
	workDir := testhelper.SetupTempModule(t, "m", map[string]string{
		"m_test.go": "package m\n\nimport \"testing\"\n\n" + testDecl + "\n",
	})
	tc, err := toolchain.New(workDir)
	require.NoError(t, err)
	wasm, err := tc.BuildPackageTest("m")
	require.NoError(t, err)
	return wasm
}
