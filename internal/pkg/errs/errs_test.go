package errs

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestError(t *testing.T) {
	errA := New("a")
	errB := New("b")
	for _, tt := range []struct {
		name    string
		err     error
		target  error
		wantIs  bool
		wantMsg string
	}{
		{name: "same kind", err: errA, target: errA, wantIs: true, wantMsg: "a"},
		{name: "with message", err: errA.With("detail"), target: errA, wantIs: true, wantMsg: "detail"},
		{name: "wrapped", err: fmt.Errorf("wrap: %w", errA.With("detail")), target: errA, wantIs: true, wantMsg: "wrap: detail"},
		{name: "other kind", err: errA, target: errB, wantIs: false, wantMsg: "a"},
		{name: "not an Error", err: errors.New("a"), target: errA, wantIs: false, wantMsg: "a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantIs, errors.Is(tt.err, tt.target))
			assert.Equal(t, tt.wantMsg, tt.err.Error())
		})
	}
}
