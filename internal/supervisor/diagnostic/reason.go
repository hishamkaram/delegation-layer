package diagnostic

import (
	"context"
	"errors"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// GUISessionUnresolvedReason marks a relayed macOS GUI session birth whose
// helper may have run owner work without a classified result.
const GUISessionUnresolvedReason = "gui_session_establishment_unresolved"

// FailureReason preserves validated queue classification while retaining
// independently observed pending or observation failures.
// A failed proof decides no queue, recovery or observation reason; it keeps
// its own class. Reasons another process decided still apply.
func FailureReason(err error) string {
	if startcontention.Only(err) {
		return string(infrapreparation.PreparationReasonSupervisorStartInProgress)
	}
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return ownerReportedFailureReason(err)
	}
	return provenFailureReason(err)
}

// provenFailureReason selects the reason of an error that carries no failed
// durability proof.
func provenFailureReason(err error) string {
	// Closure-only maintenance and joined faults cannot supply queue activity.
	// Legacy errors may lack an assessment; preserve their pure busy reason.
	queueBusy := maintenancepolicy.MaintenanceBusy(err)
	var maintenance *maintenancepolicy.MaintenanceError
	if errors.As(err, &maintenance) && maintenance.Assessment.ActiveWork != "present" {
		queueBusy = false
	}
	var recovery *recoveryfault.PrivateRecoveryError
	if errors.As(err, &recovery) && infrapreparation.PreparationReason(recovery.ReasonCode).Validate() == nil {
		// An explicit empty reason carries no queue witness across transport.
		if recovery.ReasonCode != "active_work" {
			queueBusy = false
		}
		if recovery.ReasonCode != "" && (recovery.ReasonCode != "active_work" || queueBusy) {
			return recovery.ReasonCode
		}
	}
	if reason := ownerReportedFailureReason(err); reason != "" {
		return reason
	}
	switch {
	case queueBusy && (prooferr.DecisionIs(err, pueue.ErrPrivateSupervisorMigrationBusy) || prooferr.DecisionIs(err, grouprecord.ErrGroupMigrationBusy)):
		return "active_work"
	case errors.Is(err, queueprotocol.ErrInFlight), errors.Is(err, commandstatus.ErrStatusOperational), errors.Is(err, queueprotocol.ErrControlLimit),
		errors.Is(err, queueprotocol.ErrUnknown), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "observation_failed"
	case prooferr.DecisionIs(err, restartstate.ErrPrivateRuntimeRestartPending):
		return string(infrapreparation.PreparationReasonRuntimeRestartPending)
	default:
		return ""
	}
}

// ownerReportedFailureReason keeps reasons decided by another process: a
// runtime restart owner or a GUI session helper.
func ownerReportedFailureReason(err error) string {
	if reason := runtimeRestartFailureReason(err); reason != "" {
		return reason
	}
	return guiSessionFailureReason(err)
}

// guiSessionFailureReason classifies a relayed GUI session birth: the helper's
// own closed classification when it reported one, otherwise unresolved. It
// precedes the deadline classification because the relay's deadline is its cause.
func guiSessionFailureReason(err error) string {
	var failed *guisession.EstablishmentFailedError
	if errors.As(err, &failed) && failed.Reason != "" && failed.Reason.Validate() == nil {
		return string(failed.Reason)
	}
	if errors.Is(err, guisession.ErrUnresolved) {
		return GUISessionUnresolvedReason
	}
	return ""
}

// Runtime owners may supply only their closed, path-free diagnostic subset.
// Reasons neither classify the underlying causes nor authorize another attempt.
func runtimeRestartFailureReason(err error) string {
	var restart *restartstate.PrivateRuntimeRestartError
	if !errors.As(err, &restart) {
		return ""
	}
	reason := restart.ReasonCode
	switch reason {
	case string(infrapreparation.PreparationReasonRuntimeRestartPending), string(infrapreparation.PreparationReasonSuccessorOwnerPending),
		string(infrapreparation.PreparationReasonSuccessorRetirementLimit), string(infrapreparation.PreparationReasonSuccessorBirthUnknown),
		string(infrapreparation.PreparationReasonSuccessorNotReady), string(infrapreparation.PreparationReasonSuccessorWaitCustodyUnknown),
		string(infrapreparation.PreparationReasonRuntimeRestartCustodyUnavailable), string(infrapreparation.PreparationReasonHistoricalOwnerPending):
		return reason
	default:
		return ""
	}
}
