package existingtask

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/tasksubmit"
)

func existingFailure(result ExistingTaskResult, stage ExistingStage, err error) ExistingTaskResult {
	result.Stage, result.Failure = stage, err
	return result
}

func existingSupervisorOptions(options ExistingTaskOptions, control pueue.Options) superroute.SupervisorOptions {
	runtime := options.Creation.Admission.Supervisor
	return superroute.SupervisorOptions{Options: control, Lookup: runtime.Lookup(), OpenStore: runtime.OpenStore, Routing: runtime.Routing}
}

func existingSubmissionOptions(options ExistingTaskOptions, control pueue.Options) tasksubmit.SubmissionOptions {
	return tasksubmit.SubmissionOptions{Supervisor: existingSupervisorOptions(options, control), RequestedRunner: options.Selection.Runner, DefaultRunner: options.Creation.Admission.Supervisor.RunnerExecutable, OpenValidationStore: options.Creation.OpenValidationStore}
}
