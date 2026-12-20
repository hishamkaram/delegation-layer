package queuerows

import (
	"fmt"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueidentity"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/internal/inventory"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func Validate(rootID string, jobs []queuestatus.Job, candidates inventory.List) error {
	labels := queueidentity.LabelCounts(jobs)
	seen := make(map[int64]bool, len(jobs))
	tasks, auxiliary := candidateSets(candidates)
	for _, job := range jobs {
		if job.ID < 0 || seen[job.ID] {
			return fmt.Errorf("%w: duplicate or invalid private queue identity", task.ErrEvidenceFault)
		}
		seen[job.ID] = true
		switch job.State {
		case queueprotocol.StateEnded:
		case queueprotocol.StateUnknown, queueprotocol.StateQueued, queueprotocol.StateRunning, queueprotocol.StateStashed:
			return maintenancepolicy.ErrRuntimeQuiescenceBusy
		default:
			return fmt.Errorf("%w: invalid private queue state", task.ErrEvidenceFault)
		}
		if job.Label == nil {
			continue
		}
		id, managed, inspectionWorker, err := queueidentity.TaskID(*job.Label, rootID)
		if err != nil {
			return err
		}
		if !managed {
			continue
		}
		present := tasks[id]
		if inspectionWorker {
			present = auxiliary[id]
		}
		if labels[*job.Label] != 1 || !present {
			return fmt.Errorf("%w: private queue label has no unique journal candidate", task.ErrEvidenceFault)
		}
	}
	return nil
}

func candidateSets(candidates inventory.List) (map[string]bool, map[string]bool) {
	tasks := make(map[string]bool, len(candidates.Tasks))
	auxiliary := make(map[string]bool, len(candidates.Inspections)+len(candidates.Workspaces))
	for _, id := range candidates.Tasks {
		tasks[id] = true
	}
	for _, id := range candidates.Inspections {
		auxiliary[id] = true
	}
	for _, id := range candidates.Workspaces {
		auxiliary[id] = true
	}
	return tasks, auxiliary
}
