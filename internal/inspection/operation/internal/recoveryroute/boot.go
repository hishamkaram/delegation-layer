package recoveryroute

import (
	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/facterr"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/settlementnative"
)

type Snapshot struct {
	Subject      settlementrecord.MaintenanceDispositionSubject
	PreviousBoot bool
}

func Resolve(subject settlementrecord.MaintenanceDispositionSubject, evidence lifetimeclosure.LifetimeEvidence, native settlementnative.OperatorDispositionNative) (*Snapshot, error) {
	boot, err := native.CurrentBootID()
	if err != nil {
		return nil, facterr.Evidence(subject.OperationID, "current_boot_identity", "native_observation_failed", err)
	}
	if !native.SameBoot(subject.BootID, boot) {
		if bootid.Compare(subject.BootID, boot) == bootid.Different {
			return &Snapshot{Subject: subject, PreviousBoot: true}, nil
		}
		return nil, facterr.Evidence(subject.OperationID, "recorded_boot_identity", "inspection_boot_unobservable", task.ErrEvidenceFault)
	}
	// The domain reader validated identity links and scope/assurance pairs.
	// A valid partial transition or exact scope belongs to canonical recovery.
	if evidence.Registration == nil || evidence.Worker == nil || evidence.Registration.Assurance == lifetimerecord.LifetimeAssuranceExact {
		return &Snapshot{Subject: subject}, nil
	}
	return nil, nil
}
