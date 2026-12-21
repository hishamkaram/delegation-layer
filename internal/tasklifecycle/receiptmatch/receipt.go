package receiptmatch

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Admission binds a single reconciliation to the task whose immutable
// receipt it proved. A missing receipt may still appear during the lookup.
type Admission struct {
	taskDir  *taskdir.TaskDir
	recorded *supervisorreceipt.SupervisorReceipt
}

// ReadForAdmission proves the receipt before its numeric ID can select or
// reject a row. Only absence permits proceeding without a recorded ID.
func ReadForAdmission(td *taskdir.TaskDir) (Admission, error) {
	if td == nil {
		return Admission{}, task.ErrEvidenceFault
	}
	receipt, err := td.ReadDurableSupervisorReceipt()
	if err != nil && !task.RecordAbsent(err) {
		return Admission{}, err
	}
	return Admission{taskDir: td, recorded: receipt}, err
}

// Receipt returns a copy for the queue identity, or nil on initial absence.
func (a Admission) Receipt() *supervisorreceipt.SupervisorReceipt {
	if a.recorded == nil {
		return nil
	}
	receipt := *a.recorded
	return &receipt
}

func (a Admission) read() (*supervisorreceipt.SupervisorReceipt, error) {
	if a.recorded != nil {
		return a.recorded, nil
	}
	if a.taskDir == nil {
		return nil, task.ErrEvidenceFault
	}
	return a.taskDir.ReadDurableSupervisorReceipt()
}

// RequireMatch reuses a proven receipt or proves a late publication before
// admitting the row. The full binding must match even when the ID agrees.
func (a Admission) RequireMatch(observation queueobservation.Observation) error {
	return matchRecordedSupervisorReceipt(observation, a.read)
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
