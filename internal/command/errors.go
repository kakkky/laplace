package command

import "github.com/kakkky/laplace/internal/pkg/errs"

var (
	ErrInvalidUsage = errs.New("invalid usage")
	// ErrTestsFailed reports that tests failed. The failures have already been
	// printed, so it is not printed again.
	ErrTestsFailed = errs.New("tests failed")
)
