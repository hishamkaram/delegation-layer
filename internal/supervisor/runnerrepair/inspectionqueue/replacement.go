package inspectionqueue

import (
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ValidateReplacement(store *taskdir.Store, replacement queueprotocol.RunnerCommandReplacement, request inspectioncontract.RequestRecord, identity queueprotocol.InspectionIdentity) error {
	if (queueprotocol.InspectionIdentity{RootID: replacement.RootID, QueueGroup: replacement.InspectionGroup}).Group() != request.Group {
		return taskfault.ErrIdentityMismatch
	}
	if request.RootID != store.RootID || request.IdentityID() != replacement.TaskID || request.Task.RootID != store.RootID || request.Task.TaskID != request.TaskID || request.Group != identity.Group() || request.Label != identity.Label() || replacement.Label != identity.Label() || request.Binding.WorkerExecutable != replacement.OldRunner {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
