package app

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/teamselection"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/teamproject"
	taskdispatchrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	taskdispatchscope "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	tasktaskcreation "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuecmd"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"

	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"

	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func dispatchRequest(a Arguments, deps Dependencies) taskdispatchrequest.DispatchRequest {
	return taskdispatchrequest.DispatchRequest{
		ExpectedTeamSelection: a.ExpectedTeamSelection,
		Origin:                a.connectorOrigin, ConnectorContext: a.connectorBinding,
		Remote: a.remoteBinding, Root: a.Root, TaskID: a.TaskID, GeneratedTaskID: a.generatedTaskID, ResumeTask: a.ResumeTask,
		Provider: a.Provider, Auto: a.Auto, Config: a.Config, InteractionOmitted: a.InteractionOmitted, Cwd: a.Cwd, BriefPath: a.Brief, BriefBytes: a.BriefBytes,
		Isolation: a.Isolation, WorkspaceID: a.WorkspaceID, Base: a.Base, WorkspaceBudget: a.WorkspaceBudget,
		WorkspaceBinding: a.workspaceBinding, Selection: supervisorAdmissionSelection(a, deps),
		TeamTarget: teamselection.Resolve(a.Values, a.teamTarget), TeamContext: a.teamContext.Clone(), ProjectRoot: a.ProjectRoot,
	}
}

func dispatchOptions(deps Dependencies, continuation bool) taskdispatchscope.DispatchOptions {
	return dispatchOptionsContext(context.Background(), deps, continuation)
}

func dispatchOptionsContext(ctx context.Context, deps Dependencies, continuation bool) taskdispatchscope.DispatchOptions {
	creationDeps := deps
	if continuation {
		creationDeps = deps.normalized()
	}
	return taskdispatchscope.DispatchOptions{
		Creation: tasktaskcreation.CreationOptions{Admission: admissionPreparationOptions(creationDeps), PublisherVersion: creationDeps.PublisherVersion, OpenValidationStore: submissionValidationStoreContext(ctx, creationDeps), ObserveValidationRoot: submissionValidationRootContext(creationDeps)},
		Catalog:  deps.normalized().Catalog, Workspace: workspaceRuntimeOptions(deps),
		OpenStore: func(root string, create bool) (*taskdir.Store, error) {
			return openStoreContext(ctx, root, deps.storeDependencies(), create)
		},
		ContinuationProfiles: func(meta metarecord.MetaRecord, environment []string) admissionprofile.Profiles {
			return profilesForEnvironment(continuationDependencies(deps, meta), environment)
		},
		Resources: deps.ResourceChecker,
		Members: func(ctx context.Context, target taskteam.TeamTarget, root, cwd, projectRoot string) (teamcontract.ResolvedMember, error) {
			return deps.teamSource(ctx).Lookup(ctx, target, root, cwd, projectRoot)
		},
		CheckTeamProject: func(ctx context.Context, reference taskteam.TeamReference, cwd, projectRoot string) error {
			return teamproject.Check(ctx, reference, cwd, projectRoot, func() []string { return deps.withCapturedEnvironmentContext(ctx).Environment })
		},
	}
}

func dispatch(a Arguments, deps Dependencies) commandResult {
	return dispatchContext(context.Background(), a, deps)
}

func dispatchContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	defer func() { result.connectorOutput = a.connectorOutput }()
	if err := prepareGuardedDispatchContext(ctx, &a, deps); err != nil {
		return commandOutcome(connectorfailure.Result(controlresponse.New("dispatch"), err))
	}
	deps = deps.withCapturedEnvironmentContext(ctx)
	options := dispatchOptionsContext(ctx, deps, a.ResumeTask != "")
	options.ResourceGuards = a.ResourceGuards
	if a.Connector.ExpectedRoot != "" {
		options.OpenStore = func(root string, _ bool) (*taskdir.Store, error) {
			store, err := openStoreContext(ctx, root, deps.storeDependencies(), false)
			if err != nil {
				return nil, err
			}
			if a.NativeAccess.DevicePath {
				_, err = store.RequireDevicePathConnectorContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject, a.Cwd)
			} else {
				_, err = store.RequireWorkspaceConnectorContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject, a.Cwd, a.Connector.Workspace())
			}
			if err != nil {
				return nil, errors.Join(err, store.Close())
			}
			return store, nil
		}
	}
	result = dispatchCommandResult(tasklifecycle.DispatchContext(ctx, dispatchRequest(a, deps), options))
	result.response, result.code, result.err = connectorreceipt.Attach(ctx, a.Values, a.connectorOrigin, func() predicate.Registry { return deps.storeDependencies().registry() }, result.response, result.code, result.err)
	return result
}

func continueTask(a Arguments, deps Dependencies) commandResult {
	return continueTaskContext(context.Background(), a, deps)
}

func continueTaskContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	defer func() { result.connectorOutput = a.connectorOutput }()
	if a.Connector.HasGuards() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.Connector.ControlTimeout)
		defer cancel()
	}
	deps = deps.withCapturedEnvironmentContext(ctx)
	options := continuecmd.ContinuationOptions{Dispatch: dispatchOptionsContext(ctx, deps, true), SuccessorTaskID: a.SuccessorTaskID}
	options.Dispatch.ResourceGuards = a.ResourceGuards
	if a.Connector.HasGuards() {
		if err := loadConnectorOrigin(ctx, &a, deps); err != nil {
			return commandOutcome(connectorfailure.Result(controlresponse.New("continue"), err))
		}
		guard := connectorrequest.Selection(a.Values, a.connectorOrigin)
		if err := guard.Validate(); err != nil {
			return commandOutcome(connectorfailure.Result(controlresponse.New("continue"), err))
		}
		options.PredecessorGuard = &guard
		var origin taskorigin.GatewayOrigin
		if err := controlinput.ReadJSON(ctx, a.Connector.SuccessorOriginFile, deps.Input, &origin); err != nil {
			return commandOutcome(connectorfailure.Result(controlresponse.New("continue"), err))
		}
		if err := taskorigin.ValidateGatewayOrigin(origin); err != nil {
			return commandOutcome(connectorfailure.Result(controlresponse.New("continue"), err))
		}
		a.connectorOrigin = &origin
		a.connectorOutput = a.connectorOutput.WithOrigin(origin)
	}
	result = continuationCommandResult(continuecmd.ContinueContext(ctx, dispatchRequest(a, deps), options))
	if a.Connector.HasGuards() {
		a.TaskID = a.SuccessorTaskID
		a.Connector.ExpectedSpecSHA256 = ""
		result.response, result.code, result.err = connectorreceipt.Attach(ctx, a.Values, a.connectorOrigin, func() predicate.Registry { return deps.storeDependencies().registry() }, result.response, result.code, result.err)
	}
	return result
}

func dispatchCommandResult(observed dispatchresult.DispatchResult) commandResult {
	return commandOutcome(dispatchview.Result(observed))
}

func continuationCommandResult(observed continuecmd.ContinuationResult) commandResult {
	if observed.Dispatch != nil {
		result := dispatchCommandResult(*observed.Dispatch)
		continuationview.Decorate(&result.response, result.err, observed)
		return result
	}
	return commandOutcome(continuationview.Failure(observed))
}
