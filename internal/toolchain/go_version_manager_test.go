package toolchain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGoVersionManager_Check(t *testing.T) {
	m := &goVersionManager{supported: []string{"go1.26", "go1.27"}}
	for _, tt := range []struct {
		name    string
		version string
		// wantErr is the message of the error check returns. It is empty if the version is supported.
		wantErr string
	}{
		{
			name:    "a supported minor version: supported",
			version: "go1.27",
		},
		{
			name:    "a patch release of it: supported",
			version: "go1.27.1",
		},
		{
			name:    "another supported minor version: supported",
			version: "go1.26.3",
		},
		{
			name:    "an older minor version: the supported versions and the latest to select",
			version: "go1.25.9",
			wantErr: "go1.25.9 is not supported (supported: go1.26, go1.27); select a supported Go with GOTOOLCHAIN, e.g. GOTOOLCHAIN=go1.27",
		},
		{
			name:    "a longer number with the same prefix: not supported",
			version: "go1.270",
			wantErr: "go1.270 is not supported (supported: go1.26, go1.27); select a supported Go with GOTOOLCHAIN, e.g. GOTOOLCHAIN=go1.27",
		},
		{
			name:    "a development version: not supported",
			version: "devel go1.28-abcdef",
			wantErr: "devel go1.28-abcdef is not supported (supported: go1.26, go1.27); select a supported Go with GOTOOLCHAIN, e.g. GOTOOLCHAIN=go1.27",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := m.check(tt.version)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, ErrUnsupportedGoVersion)
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}
