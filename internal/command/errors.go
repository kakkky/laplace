package command

var ErrInvalidUsage = &Error{kind: "invalid usage"}

// Error is an error returned by a command. Errors of the same kind match with
// errors.Is regardless of their messages.
type Error struct {
	kind string
	msg  string
}

func (e *Error) Error() string {
	return e.msg
}

func (e *Error) With(msg string) *Error {
	return &Error{kind: e.kind, msg: msg}
}

func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok {
		return false
	}
	return e.kind == t.kind
}
