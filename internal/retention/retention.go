// Package retention decides whether one closed task's history may be retired.
// It is pure: each fact is gathered by its owner and every unknown fact
// refuses. Decide performs no I/O and reads no clock.
package retention

import "time"

// Closure is the canonical execution-closure observation for the task.
type Closure uint8

const (
	ClosureUnknown Closure = iota
	// ClosureExecuted is a proven native lifetime closure.
	ClosureExecuted
	// ClosureNeverStarted is a proven permanent launch refusal with no
	// execution evidence.
	ClosureNeverStarted
	// ClosureOwnerBusy means a task exclusion is held by another owner.
	ClosureOwnerBusy
	// ClosureUnproven means closure could not be positively proven.
	ClosureUnproven
)

// Publication is the task's publication evidence, classified by its owner.
type Publication uint8

const (
	PublicationUnknown Publication = iota
	PublicationCommitted
	PublicationRejected
	// PublicationClosedUnsealed has no seal and no outcome after closure.
	PublicationClosedUnsealed
	// PublicationNeverStarted has no seal, payload or outcome.
	PublicationNeverStarted
	// PublicationSealedUnpublished must be collected before retirement.
	PublicationSealedUnpublished
	// PublicationInvalid is malformed or contradictory evidence.
	PublicationInvalid
)

// Session is the state of the task's own continuation-session claim.
type Session uint8

const (
	SessionUnknown Session = iota
	// SessionNone means the task holds no session claim.
	SessionNone
	// SessionReleased means the claim has a durable release whose recorded
	// digest is a valid terminal proof of this task.
	SessionReleased
	// SessionReleasePending means the claim has no release record.
	SessionReleasePending
	// SessionReleaseMismatch means the release digest is not a valid proof.
	SessionReleaseMismatch
)

// Observation is a positively observed presence or absence.
type Observation uint8

const (
	ObservationUnknown Observation = iota
	ObservationAbsent
	ObservationPresent
	// ObservationUnavailable means the owner could not be read passively. It
	// never proves absence.
	ObservationUnavailable
)

// Schedule is the state of any scheduler occurrence bound to the task.
type Schedule uint8

const (
	ScheduleUnknown Schedule = iota
	// ScheduleNone means no occurrence names the task.
	ScheduleNone
	// ScheduleReleasedFinal means every occurrence is released with a final
	// committed, rejected or not_created projection.
	ScheduleReleasedFinal
	// ScheduleUnresolved means an occurrence is active, unknown or closed
	// without a final projection.
	ScheduleUnresolved
	// ScheduleUnavailable means the scheduler store could not be read.
	ScheduleUnavailable
)

// Facts are every eligibility fact for one task. Task-storage facts come from
// the task store; External facts come from their own owners.
type Facts struct {
	Closure     Closure
	ClosedAt    time.Time
	Publication Publication
	Session     Session
	// NamespaceRefusal is a permanent namespace refusal of the task ID.
	NamespaceRefusal Observation
	GatewayOrigin    Observation
	// RemoteDependency is a remote task binding or managed remote-byte use.
	RemoteDependency Observation
	// WorkspaceBinding is a workspace binding in the immutable request.
	WorkspaceBinding Observation
	External         ExternalFacts
}

// ExternalFacts are owned outside task storage and gathered by the caller.
type ExternalFacts struct {
	QueueRow              Observation
	CustodyReleasePending Observation
	Schedule              Schedule
	WorkspaceRegistration Observation
}

// Reason is a stable snake_case refusal code.
type Reason string

const (
	ReasonFactsIncomplete        Reason = "facts_incomplete"
	ReasonClosureUnproven        Reason = "closure_unproven"
	ReasonOwnerBusy              Reason = "owner_busy"
	ReasonNamespaceRefused       Reason = "namespace_refused"
	ReasonCollectRequired        Reason = "collect_required"
	ReasonPublicationInvalid     Reason = "publication_invalid"
	ReasonTooRecent              Reason = "too_recent"
	ReasonGatewayOrigin          Reason = "gateway_origin"
	ReasonRemoteDependency       Reason = "remote_dependency"
	ReasonWorkspaceBound         Reason = "workspace_bound"
	ReasonSessionReleasePending  Reason = "session_release_pending"
	ReasonSessionReleaseMismatch Reason = "session_release_mismatch"
	ReasonQueueRowPresent        Reason = "queue_row_present"
	ReasonCustodyPending         Reason = "custody_pending"
	ReasonScheduleUnresolved     Reason = "schedule_unresolved"
	ReasonQueueUnobserved        Reason = "queue_unobserved"
	ReasonCustodyUnobserved      Reason = "custody_unobserved"
	ReasonScheduleUnobserved     Reason = "schedule_unobserved"
)

// Decision is Eligible, or a refusal with exactly one Reason.
type Decision struct {
	Eligible bool
	Reason   Reason
}

// Eligible reports an accepted decision.
func Eligible() Decision { return Decision{Eligible: true} }

// Refused reports a refusal for reason.
func Refused(reason Reason) Decision { return Decision{Reason: reason} }

// Decide applies every exclusion in a fixed order and returns the first
// refusal. A task is eligible only when every fact is positively proven and
// its closure time is strictly before cutoff. A refused namespace is reported
// first: it is permanent and decisive whether or not closure is provable.
func Decide(facts Facts, cutoff time.Time) Decision {
	checks := []func(Facts, time.Time) Reason{
		refusedNamespaceReason,
		closureReason,
		namespaceReason,
		publicationReason,
		ageReason,
		bindingReason,
		sessionReason,
		externalReason,
	}
	for _, check := range checks {
		if reason := check(facts, cutoff); reason != "" {
			return Refused(reason)
		}
	}
	return Eligible()
}

func closureReason(facts Facts, _ time.Time) Reason {
	switch facts.Closure {
	case ClosureExecuted, ClosureNeverStarted:
		return ""
	case ClosureOwnerBusy:
		return ReasonOwnerBusy
	case ClosureUnproven:
		return ReasonClosureUnproven
	case ClosureUnknown:
		return ReasonFactsIncomplete
	}
	return ReasonFactsIncomplete
}

func refusedNamespaceReason(facts Facts, _ time.Time) Reason {
	if facts.NamespaceRefusal == ObservationPresent {
		return ReasonNamespaceRefused
	}
	return ""
}

func namespaceReason(facts Facts, _ time.Time) Reason {
	return observationReason(facts.NamespaceRefusal, ReasonNamespaceRefused)
}

// publicationReason also requires publication to agree with the closure kind:
// only a never-started closure has never-started publication.
func publicationReason(facts Facts, _ time.Time) Reason {
	neverStarted := facts.Closure == ClosureNeverStarted
	switch facts.Publication {
	case PublicationCommitted, PublicationRejected, PublicationClosedUnsealed:
		if neverStarted {
			return ReasonPublicationInvalid
		}
		return ""
	case PublicationNeverStarted:
		if !neverStarted {
			return ReasonPublicationInvalid
		}
		return ""
	case PublicationSealedUnpublished:
		return ReasonCollectRequired
	case PublicationInvalid:
		return ReasonPublicationInvalid
	case PublicationUnknown:
		return ReasonFactsIncomplete
	}
	return ReasonFactsIncomplete
}

func ageReason(facts Facts, cutoff time.Time) Reason {
	if facts.ClosedAt.IsZero() || cutoff.IsZero() {
		return ReasonFactsIncomplete
	}
	if !facts.ClosedAt.Before(cutoff) {
		return ReasonTooRecent
	}
	return ""
}

func bindingReason(facts Facts, _ time.Time) Reason {
	for _, check := range []struct {
		observation Observation
		reason      Reason
	}{
		{facts.GatewayOrigin, ReasonGatewayOrigin},
		{facts.RemoteDependency, ReasonRemoteDependency},
		{facts.WorkspaceBinding, ReasonWorkspaceBound},
		{facts.External.WorkspaceRegistration, ReasonWorkspaceBound},
	} {
		if reason := observationReason(check.observation, check.reason); reason != "" {
			return reason
		}
	}
	return ""
}

func sessionReason(facts Facts, _ time.Time) Reason {
	switch facts.Session {
	case SessionNone, SessionReleased:
		return ""
	case SessionReleasePending:
		return ReasonSessionReleasePending
	case SessionReleaseMismatch:
		return ReasonSessionReleaseMismatch
	case SessionUnknown:
		return ReasonFactsIncomplete
	}
	return ReasonFactsIncomplete
}

func externalReason(facts Facts, _ time.Time) Reason {
	if reason := externalObservationReason(facts.External.QueueRow, ReasonQueueRowPresent, ReasonQueueUnobserved); reason != "" {
		return reason
	}
	if reason := externalObservationReason(facts.External.CustodyReleasePending, ReasonCustodyPending, ReasonCustodyUnobserved); reason != "" {
		return reason
	}
	switch facts.External.Schedule {
	case ScheduleNone, ScheduleReleasedFinal:
		return ""
	case ScheduleUnresolved:
		return ReasonScheduleUnresolved
	case ScheduleUnavailable:
		return ReasonScheduleUnobserved
	case ScheduleUnknown:
		return ReasonFactsIncomplete
	}
	return ReasonFactsIncomplete
}

// externalObservationReason names an owner that could not be read passively
// with its own reason, so an operator can tell it from missing facts.
func externalObservationReason(observation Observation, present, unobserved Reason) Reason {
	if observation == ObservationUnavailable {
		return unobserved
	}
	return observationReason(observation, present)
}

func observationReason(observation Observation, present Reason) Reason {
	switch observation {
	case ObservationAbsent:
		return ""
	case ObservationPresent:
		return present
	case ObservationUnknown, ObservationUnavailable:
		return ReasonFactsIncomplete
	}
	return ReasonFactsIncomplete
}
