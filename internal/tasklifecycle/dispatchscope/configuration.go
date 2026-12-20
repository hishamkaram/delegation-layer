package dispatchscope

import (
	"context"

	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcegate"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func (options DispatchOptions) StaticAdmission() admissionstatic.StaticOptions {
	return admissionstatic.StaticOptions{Catalog: options.Catalog, Profiles: options.Creation.Admission.Profiles}
}

// WorkspaceOptions derives the workspace operation scope from the launch
// environment Profiles owns, so Git validation sees the same scope.
func (options DispatchOptions) WorkspaceOptions() workspacesubmission.OperationOptions {
	workspace := options.Workspace
	workspace.Environment = options.Creation.Admission.Profiles.Environment()
	return workspace
}

func (options DispatchOptions) OpenTaskStore(root string, create bool) (*taskdir.Store, error) {
	if options.OpenStore == nil {
		return nil, task.ErrEvidenceFault
	}
	return options.OpenStore(root, create)
}

// ResourceOptions selects the current launch scope and the continuation's
// invocation-local assessment. The gate still rechecks the final binding.
func (options DispatchOptions) ResourceOptions() resourcegate.Options {
	return resourcegate.Options{
		Resources: options.Resources, ResourceGuards: options.ResourceGuards,
		Supervisor: options.Creation.Admission.Supervisor, Initial: options.initial,
	}
}

func (options *DispatchOptions) CheckContinuationResources(ctx context.Context, selection supervisorconfiguration.AdmissionSelection, root string) (*resourceadmission.Assessment, error) {
	return options.initial.CheckContinuation(ctx, selection, root, options.ResourceOptions())
}
