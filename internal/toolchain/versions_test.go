package toolchain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsSupportedGoVersion(t *testing.T) {
	for _, tt := range []struct {
		goversion string
		want      bool
	}{
		{goversion: "go1.27", want: true},
		{goversion: "go1.27.1", want: true},
		{goversion: "go1.26.3", want: false},
		{goversion: "go1.270", want: false},
		{goversion: "devel go1.28-abcdef", want: false},
	} {
		t.Run(tt.goversion, func(t *testing.T) {
			assert.Equal(t, tt.want, IsSupportedGoVersion(tt.goversion))
		})
	}
}
