package errors

import "errors"

// These aliased values are added to avoid conflicting imports of standard `errors`
// package and this `errors` package where these functions are needed.
var (
	Is  = errors.Is
	As  = errors.As
	New = errors.New
)

// AsType calls errors.AsType. It is a function, not a var like the ones above,
// because Go cannot store a generic function in a var.
func AsType[E error](err error) (E, bool) {
	return errors.AsType[E](err)
}

var (
	ErrUnauthenticated     = errors.New("not authenticated")
	ErrForbidden           = errors.New("not authorized")
	ErrInvalidUUID         = errors.New("invalid syntax of uuid")
	ErrNotFound            = errors.New("not found")
	ErrInternalServerError = errors.New("internal server error")
)
