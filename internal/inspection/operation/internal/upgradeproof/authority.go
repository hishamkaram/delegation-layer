package upgradeproof

import (
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/admissionread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func CheckOwnership(ownership string) error {
	if ownership != taskmeta.RunnerOwnershipManaged {
		return task.ErrEvidenceFault
	}
	return nil
}

func New(digest string) contract.ManagedWorkerUpgradeRecord {
	return contract.ManagedWorkerUpgradeRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: digest}
}

func Read(tx *taskdir.ControlTransaction) (contract.ManagedWorkerUpgradeRecord, error) {
	var record contract.ManagedWorkerUpgradeRecord
	readErr := tx.Read(recordname.WorkerUpgrade, &record)
	return record, admissionread.Fault(tx, readErr)
}

func Authorized(record contract.ManagedWorkerUpgradeRecord, err error, digest string) (bool, error) {
	// Only a direct absence means no authorization; a failed proof joined
	// with an absence stays uncertain, which a retry resolves.
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if record.SchemaVersion != task.SchemaVersion || record.RequestSHA256 != digest {
		return false, task.ErrEvidenceFault
	}
	return true, nil
}
