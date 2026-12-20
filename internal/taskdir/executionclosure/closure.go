package executionclosure

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
)

// ConnectorClosureKind names canonical closure policy, independent of queue state.
type ConnectorClosureKind string

const (
	ConnectorClosureRegisteredNative      ConnectorClosureKind = "registered-native"
	ConnectorClosureRegisteredRecovered   ConnectorClosureKind = "registered-recovered"
	ConnectorClosureLegacyPreviousBoot    ConnectorClosureKind = "legacy-previous-boot"
	ConnectorClosureUnregisteredRecovered ConnectorClosureKind = "unregistered-recovered"
	ConnectorClosureNeverStarted          ConnectorClosureKind = "never-started"
)

// ConnectorExecutionClosure references an actual immutable lifetime/stop record.
// It is a verified observation, never a new task outcome or persisted ledger.
type ConnectorExecutionClosure struct {
	Kind            ConnectorClosureKind `json:"kind"`
	ReferenceSHA256 string               `json:"reference_sha256"`
}

type ConnectorClosurePendingReason string

const (
	ConnectorClosureOwnerBusy       ConnectorClosurePendingReason = "owner_busy"
	ConnectorClosureMissingOwner    ConnectorClosurePendingReason = "missing_owner"
	ConnectorClosurePartialEvidence ConnectorClosurePendingReason = "partial_evidence"
	ConnectorClosureUnproven        ConnectorClosurePendingReason = "closure_unproven"
)

type ConnectorExecutionClosureObservation struct {
	Proof         *ConnectorExecutionClosure
	PendingReason ConnectorClosurePendingReason
	// MemoRecordFailure is set only by ProveTaskExecutionClosureContext when
	// Proof stands but writing its closure memo failed. It never weakens the
	// proof; the caller reports it, and a later owner records the memo again.
	MemoRecordFailure error
}

// Selection names records to read. It confers no authority over those records.
type Selection struct {
	Kind      ConnectorClosureKind
	Reference string
	Names     []string
}

func Native(closure lifetimeclosure.LifetimeClosure, evidence lifetimeclosure.LifetimeEvidence) (*Selection, error) {
	kind, err := nativeKind(closure.Kind)
	if err != nil {
		return nil, err
	}
	var reference string
	switch closure.Reference {
	case lifetimeclosure.LifetimeClosureReferenceWorkerWait:
		if evidence.WorkerWait == nil {
			return nil, task.ErrEvidenceFault
		}
		reference = filepath.Join(lifetimepath.Directory, lifetimepath.WorkerWaitName)
	case lifetimeclosure.LifetimeClosureReferenceTermination:
		if evidence.Termination == nil {
			return nil, task.ErrEvidenceFault
		}
		reference = filepath.Join(lifetimepath.Directory, lifetimepath.TerminationName)
	case lifetimeclosure.LifetimeClosureReferenceNone:
		return nil, task.ErrEvidenceFault
	}
	if reference == "" {
		return nil, task.ErrEvidenceFault
	}
	return &Selection{Kind: kind, Reference: reference, Names: evidenceNames(evidence)}, nil
}

func evidenceNames(evidence lifetimeclosure.LifetimeEvidence) []string {
	names := []string{}
	for _, record := range []struct {
		name    string
		present bool
	}{
		{lifetimepath.IntentName, evidence.Intent != nil},
		{lifetimepath.RegistrationName, evidence.Registration != nil},
		{lifetimepath.WorkerName, evidence.Worker != nil},
		{lifetimepath.WorkerWaitName, evidence.WorkerWait != nil},
		{lifetimepath.TerminationName, evidence.Termination != nil},
	} {
		if record.present {
			names = append(names, filepath.Join(lifetimepath.Directory, record.name))
		}
	}
	for _, launch := range evidence.Launches {
		names = append(names, filepath.Join(lifetimepath.Directory, launchinventory.TaskName(launch.Sequence)))
	}
	return names
}

func nativeKind(kind lifetimeclosure.LifetimeClosureKind) (ConnectorClosureKind, error) {
	switch kind {
	case lifetimeclosure.LifetimeClosureRegisteredNative:
		return ConnectorClosureRegisteredNative, nil
	case lifetimeclosure.LifetimeClosureRegisteredRecovered:
		return ConnectorClosureRegisteredRecovered, nil
	case lifetimeclosure.LifetimeClosureLegacyPreviousBoot:
		return ConnectorClosureLegacyPreviousBoot, nil
	case lifetimeclosure.LifetimeClosureUnregisteredRecovered:
		return ConnectorClosureUnregisteredRecovered, nil
	case lifetimeclosure.LifetimeClosureOpen:
		return "", task.ErrEvidenceFault
	}
	return "", task.ErrEvidenceFault
}
