package closure

import (
	"errors"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// ClosureEvidence is the canonical lifetime-closure subset a qualified
// receipt records. Its four values use the CaptureReceipt field encoding.
type ClosureEvidence struct {
	Kind              lifetimeclosure.LifetimeClosureKind
	TerminationSHA256 string
	WorkerWaitSHA256  string
	UnlaunchedSHA256  string
}

// ValidateClosureEvidence accepts exactly one closed-lifetime evidence shape
// and reports whether its worker may have run. An unlaunched or unregistered
// recovered lifetime never ran its worker; open or registration-only kinds are
// not recorded closure evidence.
func ValidateClosureEvidence(closure ClosureEvidence) (workerMayHaveRun bool, err error) {
	switch closure.Kind {
	case lifetimeclosure.LifetimeClosureUnregisteredRecovered:
		if closure.TerminationSHA256 != "" || closure.UnlaunchedSHA256 != "" {
			return false, taskfault.ErrIdentityMismatch
		}
		return false, taskdigest.ValidateSHA256(closure.WorkerWaitSHA256)
	case lifetimeclosure.LifetimeClosureLegacyPreviousBoot:
		if closure.WorkerWaitSHA256 != "" || closure.UnlaunchedSHA256 != "" {
			return false, taskfault.ErrIdentityMismatch
		}
		return true, taskdigest.ValidateSHA256(closure.TerminationSHA256)
	case "":
		return validateRecordedClosure(closure)
	case lifetimeclosure.LifetimeClosureOpen, lifetimeclosure.LifetimeClosureRegisteredNative, lifetimeclosure.LifetimeClosureRegisteredRecovered:
		return false, taskfault.ErrInvalidEnum
	default:
		return false, taskfault.ErrInvalidEnum
	}
}

func validateRecordedClosure(closure ClosureEvidence) (bool, error) {
	if closure.UnlaunchedSHA256 == "" {
		return true, errors.Join(taskdigest.ValidateSHA256(closure.TerminationSHA256), taskdigest.ValidateSHA256(closure.WorkerWaitSHA256))
	}
	if closure.TerminationSHA256 != "" || closure.WorkerWaitSHA256 != "" {
		return false, taskfault.ErrIdentityMismatch
	}
	return false, taskdigest.ValidateSHA256(closure.UnlaunchedSHA256)
}
