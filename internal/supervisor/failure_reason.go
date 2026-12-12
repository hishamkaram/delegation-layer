package supervisor

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/inspection"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

// GUISessionUnresolvedReason marks a relayed macOS GUI session birth whose
// helper may have run owner work without a classified result.
const GUISessionUnresolvedReason = "gui_session_establishment_unresolved"

// FailureReason preserves validated queue classification while retaining
// independently observed pending or observation failures.
func FailureReason(err error) string {
	// Closure-only maintenance and joined faults cannot supply queue activity.
	// Legacy errors may lack an assessment; preserve their pure busy reason.
	queueBusy := MaintenanceBusy(err)
	var maintenance *MaintenanceError
	if errors.As(err, &maintenance) && maintenance.Assessment.ActiveWork != "present" {
		queueBusy = false
	}
	var recovery *pueue.PrivateRecoveryError
	if errors.As(err, &recovery) && infrastructure.PreparationReason(recovery.ReasonCode).Validate() == nil {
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
	case queueBusy && (errors.Is(err, pueue.ErrPrivateSupervisorMigrationBusy) || errors.Is(err, inspection.ErrGroupMigrationBusy)):
		return "active_work"
	case errors.Is(err, pueue.ErrInFlight), errors.Is(err, pueue.ErrStatusOperational), errors.Is(err, pueue.ErrControlLimit),
		errors.Is(err, pueue.ErrUnknown), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "observation_failed"
	case errors.Is(err, pueue.ErrPrivateRuntimeRestartPending):
		return string(infrastructure.PreparationReasonRuntimeRestartPending)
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
	var restart *pueue.PrivateRuntimeRestartError
	if !errors.As(err, &restart) {
		return ""
	}
	reason := restart.ReasonCode
	switch reason {
	case string(infrastructure.PreparationReasonRuntimeRestartPending), string(infrastructure.PreparationReasonSuccessorOwnerPending),
		string(infrastructure.PreparationReasonSuccessorRetirementLimit), string(infrastructure.PreparationReasonSuccessorBirthUnknown),
		string(infrastructure.PreparationReasonSuccessorNotReady), string(infrastructure.PreparationReasonSuccessorWaitCustodyUnknown),
		string(infrastructure.PreparationReasonRuntimeRestartCustodyUnavailable), string(infrastructure.PreparationReasonHistoricalOwnerPending):
		return reason
	default:
		return ""
	}
}
