// Package errs provides the error type with which the packages of laplace
// define kinds of errors. The variables of the kinds live in the packages
// that return them.
package errs

// Error is an error of a kind. Errors of the same kind match with errors.Is,
// whatever their messages.
type Error struct {
	kind string
	msg  string
}

// New returns an error of kind, with kind as its message.
func New(kind string) *Error {
	return &Error{kind: kind, msg: kind}
}

// With returns an error of the same kind with msg as its message.
func (e *Error) With(msg string) *Error {
	return &Error{kind: e.kind, msg: msg}
}

func (e *Error) Error() string {
	return e.msg
}

// Is reports whether target is an *Error of the same kind.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok {
		return false
	}
	return e.kind == t.kind
}
