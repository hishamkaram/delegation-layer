package controlwire

import (
	"errors"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

// commandCompletionRecordKind is the owner's wire kind for a failed result.
// Only a whole-error ordinary completion or pure errno keeps its typed kind.
// Any independent reader, protocol, or mixed fault stays operational so the
// reader can never see it as a clean exit or errno.
func commandCompletionRecordKind(result transport.CommandResult) (kind string, errno int) {
	completion := commandclass.Classify(result.Err)
	switch {
	case completion.Kind == commandclass.Exit && result.Started:
		return "exit", 0
	case completion.Kind == commandclass.Errno:
		return "errno", int(completion.Errno)
	case !result.Started:
		return "start", 0
	default:
		return "wait", 0
	}
}

// validateControlOwnerErrorFields requires an error kind exactly when an error
// is present, an error for every nonzero exit, and a natural nonzero exit for
// the exit kind.
func validateControlOwnerErrorFields(record *Result) error {
	if record.ErrorMessage == "" {
		if record.ErrorKind != "" || record.Errno != 0 || (record.Started && record.ExitCode > 0) {
			return protocol.ErrConfiguration
		}
		return nil
	}
	if record.ErrorKind == "" || (record.ErrorKind == "exit" && (!record.Started || record.ExitCode <= 0)) {
		return protocol.ErrConfiguration
	}
	return nil
}

// controlErrnoError is a pure errno received from the owner. It keeps the
// owner's diagnostic text and unwraps only to the errno, so the reader
// classifies it exactly as the owner did.
type controlErrnoError struct {
	errno   syscall.Errno
	message string
}

func (e *controlErrnoError) Error() string { return e.message }

func (e *controlErrnoError) Unwrap() error { return e.errno }

func controlOwnerErrorFromRecord(record *Result) (error, error) {
	if record.ErrorMessage == "" {
		if record.ControlLimit {
			return protocol.ErrControlLimit, nil
		}
		return nil, nil
	}
	var resultErr error
	switch record.ErrorKind {
	case "exit":
		resultErr = NewExitError(record.ExitCode, record.ErrorMessage)
	case "errno":
		if record.Errno <= 0 {
			return nil, protocol.ErrConfiguration
		}
		resultErr = &controlErrnoError{errno: syscall.Errno(record.Errno), message: record.ErrorMessage}
	case "start", "wait":
		resultErr = errors.New(record.ErrorMessage)
	default:
		return nil, protocol.ErrConfiguration
	}
	if record.ControlLimit {
		resultErr = errors.Join(resultErr, protocol.ErrControlLimit)
	}
	return resultErr, nil
}
