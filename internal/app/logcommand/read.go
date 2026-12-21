package logcommand

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/logread"

	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Read(ctx context.Context, response controlresponse.Envelope, store *taskdir.Store, td *taskdir.TaskDir) (controlresponse.Envelope, int, error) {
	inspection, descriptors, err := logread.ReadLogsContext(ctx, td)
	err = tasktarget.Classify(ctx, store, response.TaskID, err)
	taskview.FillInspection(&response, inspection)
	response.Raw = descriptors
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	return response, 0, nil
}
