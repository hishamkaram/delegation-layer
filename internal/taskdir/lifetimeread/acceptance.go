package lifetimeread

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// LifetimeEvidenceAccept is a caller's pure decision on lifetime records it
// would act on. An error refuses them before any barrier is spent.
type LifetimeEvidenceAccept func(lifetimeclosure.LifetimeEvidence) error

// AcceptLifetimeEvidence accepts whatever records exist.
func AcceptLifetimeEvidence(lifetimeclosure.LifetimeEvidence) error { return nil }

// AcceptClosed refuses the durability barrier for evidence that does
// not resolve closed, which grants nothing.
func AcceptClosed(evidence lifetimeclosure.LifetimeEvidence) error {
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return err
	}
	if !closure.Closed() {
		return errNotClosed
	}
	return nil
}

var errNotClosed = errors.New("lifetime is not closed")

func Terminated(record *lifetimerecord.LifetimeTerminationRecord, err error, cause string) (bool, error) {
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return record.ScopeEmpty && (cause == "" || record.Cause == cause), nil
}

// NotClosedOnly recognizes the pre-barrier refusal returned by AcceptClosed.
// A separate cleanup or proof fault must still reach the caller.
func NotClosedOnly(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, errNotClosed) })
}
