package existingtask

import (
	"context"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspacetaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"
)

func recordExistingCapture(ctx context.Context, store *taskdir.Store, saved taskspec.TaskRecord) error {
	if err := workspacetaskuse.RecordTaskCaptureContext(ctx, store, saved); err != nil {
		return admissionfailure.WithStage("record-workspace-capture", err)
	}
	return nil
}
