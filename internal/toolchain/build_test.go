package toolchain

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/pkg/testhelper"
)

func TestBuildPackageTest(t *testing.T) {
	for _, tt := range []struct {
		name     string
		files    map[string][]string
		wantErr  error
		wantWasm bool
	}{
		{
			name: "with tests",
			files: map[string][]string{
				"a_test.go": {
					`package m`,
					`import "testing"`,
					`func TestA(t *testing.T) {}`,
				},
			},
			wantWasm: true,
		},
		{
			name: "cgo",
			files: map[string][]string{
				"cgo.go": {
					`package m`,
					`// #include <stdlib.h>`,
					`import "C"`,
					`func Abs(x int) int { return int(C.abs(C.int(x))) }`,
				},
				"cgo_test.go": {
					`package m`,
					`import "testing"`,
					`func TestAbs(t *testing.T) { Abs(-1) }`,
				},
			},
			wantErr: ErrBuildFailed,
		},
		{
			name: "type error",
			files: map[string][]string{
				"a_test.go": {
					`package m`,
					`import "testing"`,
					`func TestA(t *testing.T) { undefinedThing() }`,
				},
			},
			wantErr: ErrBuildFailed,
		},
		{
			name: "syntax error",
			files: map[string][]string{
				"a_test.go": {
					`package m`,
					`func {`,
				},
			},
			wantErr: ErrSetupFailed,
		},
		{
			name: "no tests",
			files: map[string][]string{
				"a.go": {`package m`},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			workDir := testhelper.SetupTempModule(t, "m", tt.files)
			tc, err := New(workDir)
			require.NoError(t, err)

			wasm, err := tc.BuildPackageTest("m")
			require.ErrorIs(t, err, tt.wantErr)
			if tt.wantWasm {
				assert.True(t, bytes.HasPrefix(wasm, []byte("\x00asm")), "not a wasm module")
				// The runtime under overlay/stdpkg imports laplace.sched_next, so the
				// import shows that the overlay applied. A wasm import is a module
				// name and a function name, each prefixed with its length.
				assert.True(t, bytes.Contains(wasm, []byte("\x07laplace\x0asched_next")), "no import of laplace.sched_next")
			} else {
				assert.Nil(t, wasm)
			}
		})
	}
}
