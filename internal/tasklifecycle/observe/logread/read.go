package logread

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

func ReadLogsContext(ctx context.Context, td *taskdir.TaskDir) (*taskfacts.TaskInspection, []logdescriptor.LogDescriptor, error) {
	inspection, err := td.InspectContext(ctx)
	if err != nil {
		return inspection, nil, err
	}
	descriptors, err := td.LogDescriptorsContext(ctx)
	return inspection, descriptors, err
}
