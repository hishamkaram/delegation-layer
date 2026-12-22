package selector

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const (
	RoleInvalid      = "release_role_invalid"
	ReplyInvalid     = "release_reply_invalid"
	VersionMismatch  = "release_version_mismatch"
	ProbeExit        = "release_probe_exit"
	ProbeTimeout     = "release_probe_timeout"
	ProbeUnconfirmed = "release_probe_unconfirmed"
)

// Only the verifier knows which role was under test. Never derive its name
// from an executable path, error text or command output.
type checkError struct {
	role  string
	code  string
	cause error
}

func failedCheck(role, code string, cause error) error {
	return &checkError{role: role, code: code, cause: cause}
}

func (e *checkError) Error() string { return e.code + ": " + e.role }
func (e *checkError) Unwrap() error { return e.cause }

// FailedCheck discloses only the static subject and category. Callers
// may identify exact classification markers added outside the verifier.
func FailedCheck(err error, markers ...error) (role, code string, additional bool) {
	failure, ok := errors.AsType[*checkError](err)
	if !ok {
		return "", "", false
	}
	return failure.role, failure.code, !onlyCheck(err, failure, markers)
}

// Detail is limited to the failed role. A sibling lock or cleanup failure
// cannot explain why a version check failed.
func Detail(err error) diagnostic.Code {
	failure, ok := errors.AsType[*checkError](err)
	if ok {
		if codes := diagnostic.Codes(failure.cause); len(codes) > 0 {
			return codes[0]
		}
	}
	return ""
}

// VerifyVersion and the previous-selection check add classification markers.
// Stop at the check itself. A sibling can have the very same underlying errno.
func onlyCheck(err error, failure *checkError, markers []error) bool {
	for _, marker := range markers {
		if prooferr.ExactCause(err, marker) {
			return true
		}
	}
	if prooferr.ExactCause(err, failure) || prooferr.ExactCause(err, ErrProbe) || prooferr.ExactCause(err, ErrConflict) {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		for _, cause := range causes {
			if !onlyCheck(cause, failure, markers) {
				return false
			}
		}
		return len(causes) != 0
	}
	child := errors.Unwrap(err)
	return child != nil && onlyCheck(child, failure, markers)
}
