package toolchain

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/testhelper"
)

func TestBuildPackageTest(t *testing.T) {
	for _, tt := range []struct {
		name     string
		files    map[string]string
		wantErr  string
		wantWasm bool
	}{
		{
			name: "with tests",
			files: map[string]string{
				"a_test.go": "package m\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
			},
			wantWasm: true,
		},
		{
			name: "cgo",
			files: map[string]string{
				"cgo.go":      "package m\n\n// #include <stdlib.h>\nimport \"C\"\n\nfunc Abs(x int) int { return int(C.abs(C.int(x))) }\n",
				"cgo_test.go": "package m\n\nimport \"testing\"\n\nfunc TestAbs(t *testing.T) { Abs(-1) }\n",
			},
			wantErr: "undefined: Abs",
		},
		{
			name: "no tests",
			files: map[string]string{
				"a.go": "package m\n",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			workDir := testhelper.SetupTempModule(t, "m", tt.files)
			tc, err := New(workDir)
			require.NoError(t, err)

			wasm, err := tc.BuildPackageTest("m")
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			if tt.wantWasm {
				assert.True(t, bytes.HasPrefix(wasm, []byte("\x00asm")), "not a wasm module")
			} else {
				assert.Nil(t, wasm)
			}
		})
	}
}
