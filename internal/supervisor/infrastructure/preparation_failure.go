package infrastructure

// PreparationCauses transports exact classified leaves without importing their
// domain owners. The app owns classification and reconstruction; this immutable
// set neither infers causes from reasons nor grants recovery authority.
type PreparationCauses uint32

const (
	PreparationCausePrivateMigrationRequired PreparationCauses = 1 << iota
	PreparationCausePrivateMigrationBusy
	PreparationCauseHistoricalTargetUnsupported
	PreparationCauseInspectionMigrationRequired
	PreparationCauseInspectionMigrationBusy
	PreparationCauseInspectionMigrationUnsupported
	PreparationCauseTransitionIncomplete
	PreparationCauseNotInitialized
	PreparationCauseEndpointRefused
	PreparationCauseBinding
	PreparationCauseConfiguration
	PreparationCauseUnknown
	PreparationCauseInFlight
	PreparationCauseStatusOperational
	PreparationCauseControlLimit
	PreparationCauseLockBusy
	PreparationCauseDeadline
	PreparationCauseCanceled
	PreparationCauseInfrastructureIdentity
	PreparationCauseTaskIdentity
	PreparationCauseEvidenceFault
	PreparationCauseRuntimeRestartPending
	PreparationCauseRuntimeQuiescenceBusy
)

const preparationKnownCauses = PreparationCausePrivateMigrationRequired |
	PreparationCausePrivateMigrationBusy | PreparationCauseHistoricalTargetUnsupported |
	PreparationCauseInspectionMigrationRequired | PreparationCauseInspectionMigrationBusy |
	PreparationCauseInspectionMigrationUnsupported | PreparationCauseTransitionIncomplete |
	PreparationCauseNotInitialized | PreparationCauseEndpointRefused | PreparationCauseBinding |
	PreparationCauseConfiguration | PreparationCauseUnknown | PreparationCauseInFlight |
	PreparationCauseStatusOperational | PreparationCauseControlLimit | PreparationCauseLockBusy |
	PreparationCauseDeadline | PreparationCauseCanceled | PreparationCauseInfrastructureIdentity |
	PreparationCauseTaskIdentity | PreparationCauseEvidenceFault | PreparationCauseRuntimeRestartPending | PreparationCauseRuntimeQuiescenceBusy

func (c PreparationCauses) Validate() error {
	if c & ^preparationKnownCauses != 0 {
		return ErrIdentity
	}
	return nil
}

type PreparationReason string

const (
	PreparationReasonSchedulingRefreshRequired    PreparationReason = "scheduling_refresh_required"
	PreparationReasonIdentityConflict             PreparationReason = "identity_conflict"
	PreparationReasonTransitionPending            PreparationReason = "transition_pending"
	PreparationReasonPublishedPairUnavailableLive PreparationReason = "published_pair_unavailable_live"
	PreparationReasonActiveWork                   PreparationReason = "active_work"
	PreparationReasonStateUnreadable              PreparationReason = "state_unreadable"
	PreparationReasonPredecessorPairUnavailable   PreparationReason = "predecessor_pair_unavailable"
	PreparationReasonObservationFailed            PreparationReason = "observation_failed"
	PreparationReasonEndpointOwnerUnknown         PreparationReason = "endpoint_owner_unknown"
	PreparationReasonEndpointRefusedLive          PreparationReason = "endpoint_refused_live"
	PreparationReasonHistoricalTargetNotReady     PreparationReason = "historical_target_not_ready"
	PreparationReasonRuntimeRestartPending        PreparationReason = "runtime_restart_pending"
	PreparationReasonSuccessorOwnerPending        PreparationReason = "successor_owner_pending"
	PreparationReasonSuccessorRetirementLimit     PreparationReason = "successor_retirement_limit"
	PreparationReasonSuccessorBirthUnknown        PreparationReason = "successor_birth_unknown"
	PreparationReasonSuccessorNotReady            PreparationReason = "successor_not_ready"
	PreparationReasonSuccessorWaitCustodyUnknown  PreparationReason = "successor_wait_custody_unknown"
)

func (r PreparationReason) Validate() error {
	switch r {
	case "", PreparationReasonSchedulingRefreshRequired, PreparationReasonIdentityConflict, PreparationReasonTransitionPending,
		PreparationReasonPublishedPairUnavailableLive, PreparationReasonActiveWork,
		PreparationReasonStateUnreadable, PreparationReasonPredecessorPairUnavailable,
		PreparationReasonObservationFailed, PreparationReasonEndpointOwnerUnknown,
		PreparationReasonEndpointRefusedLive, PreparationReasonHistoricalTargetNotReady,
		PreparationReasonRuntimeRestartPending, PreparationReasonSuccessorOwnerPending,
		PreparationReasonSuccessorRetirementLimit, PreparationReasonSuccessorBirthUnknown,
		PreparationReasonSuccessorNotReady, PreparationReasonSuccessorWaitCustodyUnknown:
		return nil
	default:
		return ErrIdentity
	}
}

// PreparationFailure belongs to one immutable outcome. A zero value means no
// failure. IndependentFault preserves opaque leaves and retained-cleanup
// markers; a reason alone never supplies a missing cause.
type PreparationFailure struct {
	Causes           PreparationCauses `json:"causes"`
	Reason           PreparationReason `json:"reason,omitempty"`
	IndependentFault bool              `json:"independent_fault"`
}

func (f PreparationFailure) Validate() error {
	if err := f.Causes.Validate(); err != nil {
		return err
	}
	if err := f.Reason.Validate(); err != nil {
		return err
	}
	if f.Reason != "" && f.Causes == 0 && !f.IndependentFault {
		return ErrIdentity
	}
	return nil
}

func (f PreparationFailure) runtimeRestartPending() bool {
	const allowed = PreparationCauseRuntimeRestartPending | PreparationCauseDeadline | PreparationCauseCanceled | PreparationCauseInFlight
	return f.Validate() == nil && !f.IndependentFault && f.Causes&PreparationCauseRuntimeRestartPending != 0 && f.Causes & ^allowed == 0
}

func (f PreparationFailure) runtimeQuiescenceBusy() bool {
	return f.Validate() == nil && f.Causes == PreparationCauseRuntimeQuiescenceBusy && !f.IndependentFault
}
