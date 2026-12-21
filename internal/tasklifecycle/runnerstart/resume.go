package runnerstart

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptwait"
)

// ResumeSupervisedRunner consumes the dispatcher's durable admission receipt.
// The supervisor already started this process, so bootstrapping it again or
// scanning its full queue cannot add authority and creates avoidable fan-out
// when many tasks start together.
func ResumeSupervisedRunner(ctx context.Context, response *projected.Observation, td *taskdir.TaskDir, supervisorOptions pueue.Options, lookup installation.ExecutableLookup) (*pueue.Client, queueobservation.Observation, error) {
	receipt, err := receiptwait.WaitRunnerSupervisorReceipt(ctx, td, pueue.PrivateControlTimeout(supervisorOptions))
	if err != nil {
		return nil, queueobservation.Observation{}, err
	}
	root := filepath.Dir(filepath.Dir(td.Dir))
	client, err := supervisorbinding.NewClient(ctx, root, receipt.SupervisorRef(), supervisorOptions, lookup)
	if err != nil {
		return nil, queueobservation.Observation{}, err
	}
	numericTaskID := receipt.NumericTaskID
	observation := queueobservation.Observation{
		Matched: true,
		State:   queueprotocol.StateRunning,
		Identity: queueprotocol.Identity{
			RootID:        receipt.RootID,
			TaskID:        receipt.TaskID,
			SpecSHA256:    receipt.SpecSHA256,
			MetaSHA256:    receipt.MetaSHA256,
			NumericTaskID: &numericTaskID,
		},
		Binding:       receipt.SupervisorRef(),
		NumericTaskID: numericTaskID,
	}
	response.Supervisor = queueview.DescribeSupervisor(observation)
	response.LivenessObserved, response.AdmissionObserved = true, true
	response.Admission = task.AdmissionAdmitted
	response.Liveness = queueview.LivenessFromQueue(observation.State)
	response.Pending = ""
	return client, observation, nil
}
