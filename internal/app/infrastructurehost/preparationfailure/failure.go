// Package preparationfailure translates between resident wire failures and domain errors.
package preparationfailure

import (
	"context"
	"errors"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	supervisordiagnostic "github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type causeMapping struct {
	cause infrapreparation.PreparationCauses
	err   error
}

// Domain owners retain sentinel identity. This local immutable table owns only
// the wire projection; neither display reasons nor Is aliases add causes.
func mappings() [25]causeMapping {
	return [25]causeMapping{
		{infrapreparation.PreparationCausePrivateMigrationRequired, queueprotocol.ErrPrivateSupervisorMigrationRequired},
		{infrapreparation.PreparationCausePrivateMigrationBusy, pueue.ErrPrivateSupervisorMigrationBusy},
		{infrapreparation.PreparationCauseHistoricalTargetUnsupported, pueue.ErrHistoricalTargetUnsupported},
		{infrapreparation.PreparationCauseInspectionMigrationRequired, grouprecord.ErrGroupMigrationRequired},
		{infrapreparation.PreparationCauseInspectionMigrationBusy, grouprecord.ErrGroupMigrationBusy},
		{infrapreparation.PreparationCauseInspectionMigrationUnsupported, grouprecord.ErrGroupMigrationUnsupported},
		{infrapreparation.PreparationCauseTransitionIncomplete, pueue.ErrPrivateSupervisorTransitionIncomplete},
		{infrapreparation.PreparationCauseNotInitialized, pueue.ErrPrivateSupervisorNotInitialized},
		{infrapreparation.PreparationCauseEndpointRefused, pueue.ErrPrivateEndpointRefused},
		{infrapreparation.PreparationCauseBinding, queueprotocol.ErrBinding},
		{infrapreparation.PreparationCauseConfiguration, queueprotocol.ErrConfiguration},
		{infrapreparation.PreparationCauseUnknown, queueprotocol.ErrUnknown},
		{infrapreparation.PreparationCauseInFlight, queueprotocol.ErrInFlight},
		{infrapreparation.PreparationCauseStatusOperational, commandstatus.ErrStatusOperational},
		{infrapreparation.PreparationCauseControlLimit, queueprotocol.ErrControlLimit},
		{infrapreparation.PreparationCauseLockBusy, task.ErrLockBusy},
		{infrapreparation.PreparationCauseDeadline, context.DeadlineExceeded},
		{infrapreparation.PreparationCauseCanceled, context.Canceled},
		{infrapreparation.PreparationCauseInfrastructureIdentity, infraorigin.ErrIdentity},
		{infrapreparation.PreparationCauseTaskIdentity, taskfault.ErrIdentityMismatch},
		{infrapreparation.PreparationCauseEvidenceFault, task.ErrEvidenceFault},
		{infrapreparation.PreparationCauseRuntimeRestartPending, restartstate.ErrPrivateRuntimeRestartPending},
		{infrapreparation.PreparationCauseRuntimeQuiescenceBusy, supervisormaintenance.ErrRuntimeQuiescenceBusy},
		{infrapreparation.PreparationCauseDaemonWaitCustody, waitcustody.ErrDaemonWaitCustody},
		{infrapreparation.PreparationCauseUncertainDurability, prooferr.ErrUncertainDurability},
	}
}

func exactCause(err error) infrapreparation.PreparationCauses {
	// Encoder-only alias: a v4 inspection-busy bit must not manufacture
	// guardian proof observations when decoded by the canonical mapping table.
	if prooferr.ExactCause(err, guardianclosure.ErrProofPending) {
		return infrapreparation.PreparationCauseInspectionMigrationBusy
	}
	for _, mapping := range mappings() {
		// Exact sentinel identity is required; Is also accepts overlapping aliases.
		if prooferr.ExactCause(err, mapping.err) {
			return mapping.cause
		}
	}
	return 0
}

// Classification happens after canonical host cleanup. Visit the entire error
// graph so neither an earlier known leaf nor a wrapper hides retained owners.
func Classify(err error) infrapreparation.PreparationFailure {
	if err == nil {
		return infrapreparation.PreparationFailure{}
	}
	failure := infrapreparation.PreparationFailure{}
	prooferr.AnyErrorNode(err, func(node error) bool {
		cause, independent := nodeFailure(node)
		failure.Causes |= cause
		failure.IndependentFault = failure.IndependentFault || independent
		return false
	})
	// The existing presentation policy selects the reason. Validate its closed
	// representation separately; a new unmapped reason remains a hard fault.
	reason := infrapreparation.PreparationReason(supervisordiagnostic.FailureReason(err))
	if reason.Validate() == nil {
		failure.Reason = reason
	} else {
		failure.IndependentFault = true
	}
	return failure
}

func nodeFailure(node error) (infrapreparation.PreparationCauses, bool) {
	_, independent := node.(interface{ RetainsResidentCleanup() })
	if joined, ok := node.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		for _, child := range children {
			independent = independent || child == nil
		}
		if len(children) > 0 {
			return 0, independent
		}
	}
	if errors.Unwrap(node) != nil {
		return 0, independent
	}
	cause := exactCause(node)
	return cause, independent || cause == 0
}

func FailureError(failure infrapreparation.PreparationFailure) error {
	var causes []error
	for _, mapping := range mappings() {
		if failure.Causes&mapping.cause != 0 {
			causes = append(causes, mapping.err)
		}
	}
	if failure.IndependentFault {
		causes = append(causes, infraprotocol.ErrOwnerRequest)
	}
	err := errors.Join(causes...)
	if err == nil {
		return nil
	}
	// The validated resident reason, including empty, owns queue classification.
	return &recoveryfault.PrivateRecoveryError{ReasonCode: string(failure.Reason), Err: err}
}

// Only a verified outcome enters this projection. Selection, transport,
// readback and Close errors stay separate until the routing caller joins them.
func OutcomeError(outcome infrapreparation.PreparationOutcome) error {
	if err := outcome.Validate(); err != nil {
		return err
	}
	cause := FailureError(outcome.Failure)
	switch outcome.Condition {
	case "":
		return nil
	case infradisposition.PreparationOK:
		if cause != nil {
			return prooferr.Classify(infraorigin.ErrIdentity, cause)
		}
		return nil
	case infradisposition.PreparationPending:
		return errors.Join(cause, infraprotocol.ErrOwnerPending)
	case infradisposition.PreparationBusy:
		if cause == nil {
			return infraprotocol.ErrOwnerBusy
		}
		return cause
	case infradisposition.PreparationIncompatible:
		return errors.Join(cause, infraprotocol.ErrOwnerIncompatible)
	case infradisposition.PreparationRefused, infradisposition.PreparationFault:
		if cause == nil {
			return infraprotocol.ErrOwnerRequest
		}
		return cause
	case infradisposition.PreparationTimeout:
		return errors.Join(cause, infraprotocol.ErrOwnerRequest, context.DeadlineExceeded)
	}
	return infraorigin.ErrIdentity
}
