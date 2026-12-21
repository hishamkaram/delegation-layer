package pueue

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

var (
	// ErrPrivateSupervisorMigrationBusy means the private supervisor still
	// owns queued, running, or uncertain work and must remain alive.
	ErrPrivateSupervisorMigrationBusy = prooferr.NewVerdict("private supervisor migration has active work")
	// ErrPrivateSupervisorTransitionIncomplete classifies a completion check
	// that refused an operation before mutation. A deferred caller must still
	// obtain a fresh canonical observation; this error grants no authority.
	ErrPrivateSupervisorTransitionIncomplete prooferr.DurabilityVerdict = privateTransitionIncompleteError{}
	// ErrPrivateSupervisorSubmissionIncomplete retains the binding-failure
	// contract of a refused submission without changing other completion checks.
	ErrPrivateSupervisorSubmissionIncomplete prooferr.DurabilityVerdict = privateTransitionIncompleteError{submission: true}
	// ErrPrivateSupervisorNotInitialized means a shared lifecycle observation
	// found no published bootstrap boundary. Callers may elect an exclusive
	// transition to initialize it, but must not create state from the read path.
	ErrPrivateSupervisorNotInitialized = prooferr.NewVerdict("private supervisor lifecycle is not initialized")
)

// The leaf identifies only the refused completion check. Generic binding,
// pending-command, and cleanup failures remain separate error-tree leaves.
type privateTransitionIncompleteError struct {
	submission bool
}

func (privateTransitionIncompleteError) DurabilityVerdict() {}

func (err privateTransitionIncompleteError) Error() string {
	if err.submission {
		return protocol.ErrBinding.Error()
	}
	return protocol.ErrPrivateSupervisorMigrationRequired.Error() + ": published private supervisor transition is incomplete"
}

func (err privateTransitionIncompleteError) Is(target error) bool {
	if target == ErrPrivateSupervisorTransitionIncomplete {
		return true
	}
	if err.submission {
		return target == protocol.ErrBinding
	}
	return target == protocol.ErrPrivateSupervisorMigrationRequired
}
