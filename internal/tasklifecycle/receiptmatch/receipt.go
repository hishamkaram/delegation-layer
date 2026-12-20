package receiptmatch

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RequireDurableSupervisorReceipt admits the task on its recorded receipt,
// so the receipt is proven durable as well as equal to the observed row.
func RequireDurableSupervisorReceipt(td *taskdir.TaskDir, observation queueobservation.Observation) error {
	if td == nil {
		return task.ErrEvidenceFault
	}
	return matchRecordedSupervisorReceipt(observation, td.ReadDurableSupervisorReceipt)
}

// ObserveSupervisorReceipt reports whether the visible receipt equals the
// observed row. It is the status view: it syncs nothing and admits nothing.
func ObserveSupervisorReceipt(td *taskdir.TaskDir, observation queueobservation.Observation) error {
	if td == nil {
		return task.ErrEvidenceFault
	}
	return matchRecordedSupervisorReceipt(observation, td.ReadSupervisorReceipt)
}

func matchRecordedSupervisorReceipt(observation queueobservation.Observation, read func() (*supervisorreceipt.SupervisorReceipt, error)) error {
	if !observation.Matched {
		return task.ErrEvidenceFault
	}
	observed, err := observation.Receipt()
	if err != nil {
		return err
	}
	recorded, err := read()
	if err != nil {
		if task.RecordAbsent(err) {
			return prooferr.Classify(task.ErrEvidenceFault, err)
		}
		return err
	}
	if *recorded != *observed {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
