package disposition

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
)

func Subject(coordinates taskrootbinding.RootContextCoordinates, receipt *supervisorreceipt.SupervisorReceipt, evidence lifetimeclosure.LifetimeEvidence, interrupted func() error) (subject taskdisposition.OperatorDispositionSubject, err error) {
	if evidence.Intent == nil || evidence.Registration == nil || evidence.Worker == nil {
		return subject, fmt.Errorf("%w: settlement requires complete intent, registration and worker identity", task.ErrEvidenceFault)
	}
	subject = taskdisposition.OperatorDispositionSubject{RootDevice: coordinates.Device, RootInode: coordinates.Inode, Receipt: *receipt, BootID: evidence.Registration.BootID, Permission: taskdisposition.OperatorPermissionSupervisorMaintenance}
	for _, item := range []struct {
		record any
		digest *string
	}{{evidence.Intent, &subject.IntentSHA256}, {evidence.Registration, &subject.RegistrationSHA256}, {evidence.Worker, &subject.WorkerSHA256}} {
		data, marshalErr := controlrecord.MarshalCanonical(item.record)
		if marshalErr != nil {
			return subject, marshalErr
		}
		*item.digest = taskdigest.ComputeSHA256(data)
	}
	subject.LaunchSetSHA256, err = launchset.LifetimeLaunchSetDigest(evidence.Launches)
	return subject, errors.Join(err, interrupted())
}

func Match(record taskdisposition.OperatorDispositionRecord, subject taskdisposition.OperatorDispositionSubject) error {
	if record.Subject != subject {
		return fmt.Errorf("%w: operator disposition no longer matches immutable task evidence", taskfault.ErrIdentityMismatch)
	}
	return nil
}

func Queue(subject taskdisposition.OperatorDispositionSubject, queue taskdisposition.OperatorDispositionQueue) error {
	if !queue.Ended || queue.NumericTaskID != subject.Receipt.NumericTaskID || queue.Label != subject.Receipt.Label {
		return fmt.Errorf("%w: settlement requires the exact matching ended supervisor row", taskfault.ErrIdentityMismatch)
	}
	return nil
}
