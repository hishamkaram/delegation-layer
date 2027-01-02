// Package startcontention names one refusal: another command held the owner
// lock of a state root, and no owner that this command could use was ready in
// time. It is the normal state while another command starts the supervisor.
package startcontention

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type inProgressError struct{ cause error }

func (*inProgressError) Error() string {
	return "another command is starting the supervisor for this state root"
}

func (e *inProgressError) Unwrap() error { return e.cause }

// InProgress marks the lock contention in cause as a start in progress.
func InProgress(cause error) error { return &inProgressError{cause} }

// Only reports whether a start in progress accounts for the whole error. A
// fault or a failed cleanup beside it makes it false. Nothing was started, so
// trying again later is safe and may succeed.
func Only(err error) bool {
	var contention *inProgressError
	return errors.As(err, &contention) && !prooferr.HasCleanup(err) && lockcontention.Only(err)
}
