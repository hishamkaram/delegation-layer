package runnerpermit

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func RequireLifetime(req *taskspec.TaskRecord, authenticated bool) error {
	if authenticated {
		return nil
	}
	if req.Workspace != nil {
		return fmt.Errorf("%w: a managed workspace requires an authenticated lifetime child", task.ErrInvalidPermit)
	}
	if req.ConnectorContext != nil {
		return fmt.Errorf("%w: a connector project requires an authenticated lifetime child", task.ErrInvalidPermit)
	}
	return nil
}
