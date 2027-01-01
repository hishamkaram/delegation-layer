package task

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// SchemaVersion defines the supported protocol JSON schema version.
const SchemaVersion = 1

// Maximum size for input brief (8 MiB).
const MaxBriefSize = 8 * 1024 * 1024

// Sentinel errors.
var (
	ErrStopAlreadyRequested = prooferr.NewVerdict("stop request already exists: no new authority")
	ErrTerminalTask         = prooferr.NewVerdict("task already has a valid terminal outcome")
	ErrRequestConflict      = prooferr.NewVerdict("immutable task request conflict: request parameters do not match existing task")
	ErrOutcomeConflict      = prooferr.NewVerdict("publication outcome conflict: candidate outcome contradicts existing valid outcome")
	ErrInvariantFault       = prooferr.NewVerdict("invariant fault: store state violates delegation invariants")
	// ErrLifetimeRecordConflict reports that a validated, durable create-once
	// lifetime record already holds a different winner. A writer returns that
	// winner with this error; the winner is never replaced.
	ErrLifetimeRecordConflict = prooferr.NewVerdict("lifetime record conflict: a different durable create-once winner exists")
	ErrLockBusy               = errors.New("lock acquisition busy")
	ErrSessionBusy            = prooferr.NewVerdict("session continuation busy: active claim belongs to another task")
	ErrAlreadySubmitted       = prooferr.NewVerdict("task already submitted")
	ErrAlreadyStarted         = prooferr.NewVerdict("task already started")
	ErrPermitAlreadyUsed      = prooferr.NewVerdict("authority permit has already been consumed")
	ErrInvalidPermit          = errors.New("invalid or nil authority permit")
	ErrNoSeal                 = prooferr.NewVerdict("evidence is not sealed: provider.exit absent")
	ErrIncompatiblePredicate  = errors.New("incompatible predicate: exact predicate reference not available")
	ErrEvidenceFault          = prooferr.NewVerdict("evidence fault: raw files do not match sealed manifest")
	// ErrStageCleanup marks a failure to remove a staging file. It never
	// decides whether the record itself was published.
	ErrStageCleanup = errors.New("stage cleanup failed")
)

// Liveness represents task execution liveness: Undetermined=0, Running=1, Ended=2.
type Liveness uint8

const (
	LivenessUndetermined Liveness = 0
	LivenessRunning      Liveness = 1
	LivenessEnded        Liveness = 2
)

func (l Liveness) String() string {
	switch l {
	case LivenessUndetermined:
		return "undetermined"
	case LivenessRunning:
		return "running"
	case LivenessEnded:
		return "ended"
	default:
		return "unknown"
	}
}

// Admission represents supervisor admission status: Unknown=0, NotAdmitted=1, Admitted=2.
type Admission uint8

const (
	AdmissionUnknown     Admission = 0
	AdmissionNotAdmitted Admission = 1
	AdmissionAdmitted    Admission = 2
)

func (a Admission) String() string {
	switch a {
	case AdmissionUnknown:
		return "unknown"
	case AdmissionNotAdmitted:
		return "not-admitted"
	case AdmissionAdmitted:
		return "admitted"
	default:
		return "unknown"
	}
}

// Publication represents outcome publication status: Unknown=0, Pending=1, Committed=2, Rejected=3.
type Publication uint8

const (
	PublicationUnknown   Publication = 0
	PublicationPending   Publication = 1
	PublicationCommitted Publication = 2
	PublicationRejected  Publication = 3
)

// Terminal reports whether publication has an authoritative committed or rejected outcome.
func (p Publication) Terminal() bool {
	return p == PublicationCommitted || p == PublicationRejected
}

func (p Publication) String() string {
	switch p {
	case PublicationUnknown:
		return "unknown"
	case PublicationPending:
		return "pending"
	case PublicationCommitted:
		return "committed"
	case PublicationRejected:
		return "rejected"
	default:
		return "unknown"
	}
}

// ParsePublication reads the name String gives. It reports false for another.
func ParsePublication(name string) (Publication, bool) {
	for _, publication := range []Publication{PublicationUnknown, PublicationPending, PublicationCommitted, PublicationRejected} {
		if publication.String() == name {
			return publication, true
		}
	}
	return PublicationUnknown, false
}

// Verdict constants.
const (
	VerdictCommitted = "committed"
	VerdictRejected  = "rejected"
)
