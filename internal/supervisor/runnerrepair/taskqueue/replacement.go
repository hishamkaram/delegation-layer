package taskqueue

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func queuedRunnerCommandReplacementContext(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, job queuestatus.Job, taskID string, td *taskdir.TaskDir) (queueprotocol.RunnerCommandReplacement, bool, error) {
	req, meta, err := td.PreparedRecords()
	if err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, err
	}
	submission, err := td.ReadSubmission()
	if err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, err
	}
	label := "delegate:" + store.RootID + ":" + taskID
	if req.RootID != store.RootID || req.TaskID != taskID || submission.RootID != store.RootID || submission.TaskID != taskID || submission.Label != label {
		return queueprotocol.RunnerCommandReplacement{}, false, taskfault.ErrIdentityMismatch
	}
	if job.Label == nil || *job.Label != label || !supervisorref.SameSupervisorIdentity(submission.Supervisor, meta.SupervisorConfig) || !supervisorref.SameSupervisorIdentity(supervisor.Binding(), submission.Supervisor) {
		return queueprotocol.RunnerCommandReplacement{}, false, queueprotocol.ErrBinding
	}
	if meta.RunnerExecutable == "" {
		return queueprotocol.RunnerCommandReplacement{}, false, task.ErrEvidenceFault
	}
	ownership, err := runneridentity.RunnerOwnershipForTaskContext(ctx, store.Root, td, meta)
	if err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, err
	}
	if ownership != taskmeta.RunnerOwnershipManaged {
		return queueprotocol.RunnerCommandReplacement{}, false, nil
	}
	return queueprotocol.RunnerCommandReplacement{
		NumericID: job.ID,
		RootID:    store.RootID,
		TaskID:    taskID,
		Label:     label,
		RootPath:  store.Root,
		OldRunner: meta.RunnerExecutable,
	}, true, nil
}
