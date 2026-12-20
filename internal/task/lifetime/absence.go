package lifetime

import (
	"fmt"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

// LifetimeWorkerWaitAbsent records a durable worker-absence witness. It is a
// completion disposition, not a successful native Wait.
const LifetimeWorkerWaitAbsent LifetimeWorkerWaitResult = "absent"

// LifetimeAbsenceProof identifies the precise witness used for a worker
// absence disposition.
type LifetimeAbsenceProof string

const (
	LifetimeAbsenceExactWorker          LifetimeAbsenceProof = "exact-worker"
	LifetimeAbsencePreviousBoot         LifetimeAbsenceProof = "previous-boot"
	LifetimeAbsenceUnregisteredDisposed LifetimeAbsenceProof = "unregistered-disposed"
)

func validateLifetimeWorkerWaitAbsenceFields(record *LifetimeWorkerWaitRecord) error {
	if record.Result != LifetimeWorkerWaitAbsent {
		if record.IntentSHA256 != "" || record.AbsenceProof != "" || record.ObservedBootID != "" {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	}
	if record.RegistrationSHA256 == "" && record.IntentSHA256 == "" {
		return taskfault.ErrIdentityMismatch
	}
	if record.RegistrationSHA256 != "" && record.IntentSHA256 != "" {
		return taskfault.ErrIdentityMismatch
	}
	if record.RegistrationSHA256 != "" {
		if err := taskdigest.ValidateSHA256(record.RegistrationSHA256); err != nil {
			return err
		}
	}
	if record.IntentSHA256 != "" {
		if err := taskdigest.ValidateSHA256(record.IntentSHA256); err != nil {
			return err
		}
	}
	if !recordtext.ValidLifetimeToken(record.ObservedBootID) {
		return taskfault.ErrIdentityMismatch
	}
	switch record.AbsenceProof {
	case LifetimeAbsenceExactWorker, LifetimeAbsencePreviousBoot, LifetimeAbsenceUnregisteredDisposed:
	default:
		return fmt.Errorf("invalid lifetime absence proof: %w", taskfault.ErrInvalidEnum)
	}
	return nil
}

func validateLifetimeWorkerWaitAbsenceResult(record *LifetimeWorkerWaitRecord) error {
	if record.ExitCode != nil || (record.WorkerSHA256 == "" && record.ChildPID != 0) ||
		(record.WorkerSHA256 != "" && record.ChildPID <= 0) {
		return taskfault.ErrIdentityMismatch
	}
	switch record.AbsenceProof {
	case LifetimeAbsenceExactWorker:
		if record.RegistrationSHA256 == "" || record.WorkerSHA256 == "" {
			return taskfault.ErrIdentityMismatch
		}
	case LifetimeAbsencePreviousBoot:
		if record.IntentSHA256 != "" && record.WorkerSHA256 != "" {
			return taskfault.ErrIdentityMismatch
		}
	case LifetimeAbsenceUnregisteredDisposed:
		if record.IntentSHA256 == "" || record.WorkerSHA256 != "" {
			return taskfault.ErrIdentityMismatch
		}
	default:
		return fmt.Errorf("invalid lifetime absence proof: %w", taskfault.ErrInvalidEnum)
	}
	return nil
}

// LifetimeWorkerWaitProvesAbsence identifies the recovered completion variant.
// Its store reader validates the witness and dependencies before it is used.
func LifetimeWorkerWaitProvesAbsence(record *LifetimeWorkerWaitRecord) bool {
	return record != nil && record.Result == LifetimeWorkerWaitAbsent
}
