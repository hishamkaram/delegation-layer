package historicaltask

import (
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Record(rootID, workspace string, brief []byte) taskspec.TaskRecord {
	return taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        rootID,
		TaskID:        strings.Repeat("b", 32),
		Provider:      "fixture:test",
		Mode:          "read-only",
		CanonicalCwd:  workspace,
		RequestedConfig: taskrequest.TaskConfig{
			Permission: "read-only",
			Budget:     "1m0s",
		},
		BudgetNanos: int64(time.Minute),
		BriefSHA256: taskdigest.ComputeSHA256(brief),
		BriefLength: int64(len(brief)),
	}
}

func Consume(permit *taskdir.SubmissionPermit) (tasksubmit.SubmitRecord, error) {
	record, err := permit.Record()
	if err != nil {
		return tasksubmit.SubmitRecord{}, err
	}
	if err = permit.Consume(); err != nil {
		return tasksubmit.SubmitRecord{}, err
	}
	if err = permit.Release(); err != nil {
		return tasksubmit.SubmitRecord{}, err
	}
	return *record, nil
}
