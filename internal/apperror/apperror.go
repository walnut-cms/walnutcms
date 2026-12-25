// Package apperror marks errors whose message is written for API clients.
//
// Services return these for input the caller can correct (validation), for
// actions the caller may not perform, and for state conflicts. Handlers send
// their message verbatim. Any other error is treated as internal: it is
// logged server-side and the client receives a generic message, so database,
// driver, and filesystem details never reach a response body.
package apperror

import (
	"errors"
	"fmt"
)

type Kind int

const (
	// KindInvalid is input the client can correct (HTTP 400).
	KindInvalid Kind = iota + 1
	// KindForbidden is an action the caller is not allowed to perform (HTTP 403).
	KindForbidden
	// KindConflict is a request that conflicts with current state (HTTP 409).
	KindConflict
)

// Error is a client-facing error. Its message is safe to return to callers.
type Error struct {
	kind    Kind
	message string
	cause   error
	// code is a stable machine-readable reason, such as
	// "translation_exists", that clients can branch on and translate. Empty
	// means the handler's generic code for the kind.
	code string
}

func (e *Error) Error() string { return e.message }

// Unwrap exposes a wrapped sentinel so errors.Is keeps working on errors
// built with Invalidf("...: %w", ErrSomething).
func (e *Error) Unwrap() error { return e.cause }

func (e *Error) Kind() Kind { return e.kind }

func (e *Error) Code() string { return e.code }

func WithCode(kind Kind, code string, message string) error {
	return &Error{kind: kind, message: message, code: code}
}

func newError(kind Kind, format string, args ...any) error {
	formatted := fmt.Errorf(format, args...)
	return &Error{kind: kind, message: formatted.Error(), cause: errors.Unwrap(formatted)}
}

func Invalid(message string) error { return &Error{kind: KindInvalid, message: message} }

// Invalidf formats a validation error. %w wraps a cause for errors.Is.
func Invalidf(format string, args ...any) error { return newError(KindInvalid, format, args...) }

func Forbidden(message string) error { return &Error{kind: KindForbidden, message: message} }

func Conflict(message string) error { return &Error{kind: KindConflict, message: message} }

// Conflictf formats a state-conflict error. %w wraps a cause for errors.Is.
func Conflictf(format string, args ...any) error { return newError(KindConflict, format, args...) }

func As(err error) (*Error, bool) {
	var target *Error
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

func IsInvalid(err error) bool {
	appErr, ok := As(err)
	return ok && appErr.kind == KindInvalid
}
