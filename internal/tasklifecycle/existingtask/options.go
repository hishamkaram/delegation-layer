package existingtask

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

type ExistingStage uint8

const (
	ExistingPreparation ExistingStage = iota
	ExistingTerminalRelease
	ExistingExplicitRunner
	ExistingStarted
	ExistingEnvironment
	ExistingProfile
	ExistingRunnerRefresh
)

type ExistingTaskOptions struct {
	// ExistingOnly forbids fresh preparation when canonical prepared records are unavailable.
	ExistingOnly    bool
	Creation        taskcreation.CreationOptions
	Selection       supervisorconfiguration.AdmissionSelection
	RequestedBudget string
	// InteractionOmitted means the retry chose no interaction mode.
	InteractionOmitted bool
	BriefPath          string
}

type ExistingTaskResult struct {
	projected.Observation
	RootID, TaskID string
	// InteractionMode is the saved task's mode, set once its records are proven.
	InteractionMode interactionmode.Mode
	Creation        *taskcreation.CreationResult
	Submission      *submissionresult.SubmissionResult
	Retried         bool
	Stage           ExistingStage
	Failure         error
	TaskCloseError  error
}
