package taskfacts

import (
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
)

// TaskEvidence contains validated local facts, never a live supervisor or OS
// observation. A missing task is represented by Exists=false. On error, callers
// may retain independently validated occurrence facts, not infer task absence.
type TaskEvidence struct {
	OperatorDisposition *taskdisposition.OperatorDispositionRecord
	TaskID              string
	Exists              bool
	Inspection          *TaskInspection
	Submission          *tasksubmit.SubmitRecord
	Receipt             *supervisorreceipt.SupervisorReceipt
	Started             *startedrecord.ProviderStartedRecord
	Seal                *exitrecord.ProviderExitRecord
	Lifetime            lifetimeclosure.LifetimeEvidence
	Stops               []StopRecord
	Logs                []logdescriptor.LogDescriptor
	OutcomeSHA256       string
}
