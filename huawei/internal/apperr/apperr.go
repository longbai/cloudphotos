// Package apperr defines errors that carry a process exit code.
package apperr

import (
	"errors"
	"fmt"
)

// Exit codes defined by the CLI contract.
const (
	OK       = 0
	Runtime  = 1
	Usage    = 2 // bad arguments or unsupported capability
	Login    = 3
	Partial  = 4 // partial failure or incomplete scan
	Mismatch = 5 // verify found differences
)

// Error wraps an error with an exit code.
type Error struct {
	Code int
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// New returns an error with the given exit code.
func New(code int, format string, args ...any) error {
	return &Error{Code: code, Err: fmt.Errorf(format, args...)}
}

// Wrap attaches an exit code to err. A nil err stays nil.
func Wrap(code int, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Code: code, Err: err}
}

// Usagef is a shortcut for a usage/capability error (exit 2).
func Usagef(format string, args ...any) error { return New(Usage, format, args...) }

// Code returns the exit code for err (0 for nil, 1 for untyped errors).
func Code(err error) int {
	if err == nil {
		return OK
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return Runtime
}

// Silent is an error whose message has already been reported; only the exit code matters.
type Silent struct{ Code int }

func (s Silent) Error() string { return fmt.Sprintf("exit status %d", s.Code) }

// ExitCode lets Silent participate in Code via errors.As on *Error.
func SilentErr(code int) error { return &Error{Code: code, Err: Silent{Code: code}} }

// IsSilent reports whether err only carries an exit code.
func IsSilent(err error) bool {
	var s Silent
	return errors.As(err, &s)
}
