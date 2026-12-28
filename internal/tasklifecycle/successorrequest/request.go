package successorrequest

import (
	admissioncontinuation "github.com/hishamkaram/delegation-layer/internal/admission/continuation"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	continuationselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection/continuation"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
)

func BuildContinuationRequest(a dispatchrequest.DispatchRequest, root string, predecessor *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte) (dispatchrequest.DispatchRequest, error) {
	if _, err := config.ParseExecutionBudget(a.Config.Budget); err != nil {
		return dispatchrequest.DispatchRequest{}, err
	}
	continuationArgs := a
	binding, err := admissioncontinuation.ContinuationConnectorContext(predecessor.ConnectorContext, a.ConnectorContext)
	if err != nil {
		return dispatchrequest.DispatchRequest{}, err
	}
	continuationArgs.ConnectorContext = binding
	continuationArgs.Origin = a.Origin.Clone()
	continuationArgs.Root = root
	continuationArgs.Auto = false
	continuationArgs.TaskID = ""
	continuationArgs.ResumeTask = predecessor.TaskID
	continuationArgs.Provider = predecessor.Provider
	continuationArgs.BriefPath = ""
	continuationArgs.BriefBytes = brief
	continuationArgs.Cwd = predecessor.CanonicalCwd
	continuationArgs.TeamTarget = nil
	continuationArgs.TeamContext = predecessor.Team.Clone()
	if predecessor.Workspace != nil {
		binding := *predecessor.Workspace
		continuationArgs.WorkspaceID = binding.ID
		continuationArgs.WorkspaceBinding = &binding
	}
	continuationArgs.Config = ContinuationConfig(predecessor.RequestedConfig, a.Config, a.InteractionOmitted)
	// The inherited mode is now the successor's choice; no provider default
	// may replace it.
	continuationArgs.InteractionOmitted = false
	if meta != nil {
		saved := meta.SupervisorConfig
		continuationArgs.Selection.SavedSupervisor = &saved
	}
	if meta != nil {
		continuationArgs.Selection.RunnerOwnership = supervisorrunneridentity.PersistedRunnerOwnership(root, meta)
		if continuationArgs.Selection.RunnerOwnership == taskmeta.RunnerOwnershipManaged {
			continuationArgs.Selection.Runner = ""
		} else if continuationArgs.Selection.Runner == "" {
			runner, err := supervisorcontinuation.ContinuationRunner(root, meta.RunnerExecutable, continuationArgs.Selection.RunnerOwnership)
			if err != nil {
				return dispatchrequest.DispatchRequest{}, err
			}
			continuationArgs.Selection.Runner = runner
		}
	}
	if continuationArgs.Selection.ConfigPath == "" && meta != nil && !supervisorroot.IsPrivateConfig(root, meta.SupervisorConfig.ConfigPath) {
		continuationArgs.Selection.ConfigPath = meta.SupervisorConfig.ConfigPath
	}
	return continuationArgs, nil
}

func ValidateContinuationMetadata(root string, selection supervisorconfiguration.AdmissionSelection, meta *taskmeta.MetaRecord) error {
	if err := ValidateContinuationEnvironment(meta); err != nil {
		return err
	}
	return continuationselection.ValidateContinuationSelection(root, selection, meta)
}
