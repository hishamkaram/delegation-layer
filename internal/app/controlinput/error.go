package controlinput

import (
	"context"
	"errors"
	"io/fs"

	"github.com/hishamkaram/delegation-layer/internal/task"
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
	case errors.Is(err, errNotRegular):
		return &Error{ReasonCode: "input_file_not_regular", message: "The JSON input path is not a regular file. Pass a file, not a directory or a symbolic link, or - for stdin.", cause: err}
	case errors.Is(err, fs.ErrPermission):
		return &Error{ReasonCode: "input_file_access_denied", message: "The operating system denied access to the JSON input file. Check its owner and mode.", cause: err}
	}
	return &Error{ReasonCode: "input_unreadable", message: "Delegate could not read the JSON input. Pass a regular file, or - for stdin.", cause: err}
}

// invalid names an input that was read but is not the expected document.
func invalid(err error) error {
	if err == nil {
		return nil
	}
	return &Error{ReasonCode: "input_json_invalid", message: "The JSON input is not the document that this command expects: it is incomplete, or a field is missing, unknown or of the wrong type. Correct it, then run the command again.", cause: err}
}
