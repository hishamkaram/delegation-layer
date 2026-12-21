package cleanup

import (
	"fmt"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueidentity"
)

func validateLegacyEndedInspectionJob(taskID string, job queuestatus.Job) error {
	if job.State != queueprotocol.StateEnded {
		return fmt.Errorf("%w: Delegate inspection %s has not ended", grouprecord.ErrGroupMigrationBusy, taskID)
	}
	return nil
}

func privateSuccessfulCleanupCandidates(rootID string, jobs []queuestatus.Job) []privateCleanupCandidate {
	labelCounts := queueidentity.LabelCounts(jobs)
	candidates := make([]privateCleanupCandidate, 0, len(jobs))
	for _, job := range jobs {
		if job.Label == nil || labelCounts[*job.Label] != 1 {
			continue
		}
		taskID, managed, inspectionWorker, labelErr := queueidentity.TaskID(*job.Label, rootID)
		if labelErr != nil || !managed {
			continue
		}
		switch job.State {
		case queueprotocol.StateEnded:
			candidates = append(candidates, privateCleanupCandidate{job: job, taskID: taskID})
		case queueprotocol.StateRunning:
			if inspectionWorker {
				candidates = append(candidates, privateCleanupCandidate{job: job, taskID: taskID, settling: true})
			}
		case queueprotocol.StateUnknown, queueprotocol.StateQueued, queueprotocol.StateStashed:
			continue
		}
	}
	return candidates
}
