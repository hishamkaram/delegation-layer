package dispatchcustody

import (
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var errTaskAdmissionCleanupUnresolved = errors.New("task admission cleanup remains unresolved")

// Error transfers the workflow's exact unresolved cleanup handles to the
// command error. It neither releases them nor creates another resource owner.
type Error struct {
	cause error
	store *taskdir.Store
}

func (e *Error) AsCleanup(target any) bool {
	dst, ok := target.(**Error)
	if ok {
		*dst = e
	}
	return ok
}

func (e *Error) Error() string { return e.cause.Error() }

func (e *Error) Unwrap() error { return e.cause }

func New(cause error, store *taskdir.Store) *Error { return &Error{cause: cause, store: store} }

// Holds compares exact ownership without transferring the borrowed handle.
func (e *Error) Holds(store *taskdir.Store) bool { return e.store == store }
func (e *Error) Pending() bool                   { return e.store != nil }

func Project(response controlresponse.Envelope, code int, cause error, store *taskdir.Store) (controlresponse.Envelope, int, error) {
	if store == nil {
		return response, code, cause
	}
	if cause == nil {
		cause = errTaskAdmissionCleanupUnresolved
		code = 1
		response.Failure = nil
	}
	cause = New(cause, store)
	if continuation := response.Continuation; continuation != nil {
		continuation.Resumable = false
		continuation.ContinueCommand = ""
	}
	response.SetError(cause)
	return response, code, cause
}
