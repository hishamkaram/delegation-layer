package dispatchidentity

import (
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
)

func Select(a dispatchrequest.DispatchRequest) (string, error) {
	if a.TaskID != "" {
		return a.TaskID, nil
	}
	if a.GeneratedTaskID != "" {
		return a.GeneratedTaskID, nil
	}
	return randomid.NewTaskID()
}
