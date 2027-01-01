package controlinput

import (
	"context"
	"errors"
	"io/fs"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Error says what is wrong with a JSON input that the caller named. Its text
// carries no path or content; the cause stays matchable.
type Error struct {
	ReasonCode string
	message    string
	cause      error
}

func (e *Error) Error() string { return e.message }
func (e *Error) Unwrap() error { return e.cause }

// Of returns what is wrong with the input when that is the whole error, or nil.
// A failed close beside it leaves the caller's own neutral text.
func Of(err error) *Error {
	var unusable *Error
	if errors.As(err, &unusable) && prooferr.Explains(unusable, err) {
		return unusable
	}
	return nil
}

var (
	errNotRegular       = errors.New("connector JSON path must be a regular file")
	errStdinUnavailable = errors.New("connector JSON stdin unavailable")
)

// unreadable names why the input could not be read at all.
func unreadable(err error) error {
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case task.RecordAbsent(err):
		return &Error{ReasonCode: "input_file_not_found", message: "The JSON input file does not exist. Check its path.", cause: err}
	case prooferr.Explains(errNotRegular, err):
		return &Error{ReasonCode: "input_file_not_regular", message: "The JSON input path is not a regular file. Pass a file, not a directory or a symbolic link, or - for stdin.", cause: err}
	case prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, fs.ErrPermission) }):
		return &Error{ReasonCode: "input_file_access_denied", message: "The operating system denied access to the JSON input file. Check its owner and mode, and the permissions of each folder above it.", cause: err}
	}
	return &Error{ReasonCode: "input_unreadable", message: "Delegate could not read the JSON input. Check that its path names a readable file, or that stdin is open if you passed -.", cause: err}
}

// invalid names an input that was read but is not the expected document.
func invalid(err error) error {
	if err == nil {
		return nil
	}
	if prooferr.Explains(controlrecord.ErrControlRecordTooBig, err) {
		return &Error{ReasonCode: "input_too_large", message: "The JSON input is larger than 1 MiB. Shorten it, then run the command again.", cause: err}
	}
	return &Error{ReasonCode: "input_json_invalid", message: "The JSON input is not the document that this command expects. Check that it is complete, that nothing follows it, and that no field is missing, unknown, repeated or of the wrong type.", cause: err}
}
