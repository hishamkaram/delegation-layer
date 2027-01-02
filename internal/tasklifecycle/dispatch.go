package tasklifecycle

import (
	"context"
	"errors"

	admissioninspectionlifetime "github.com/hishamkaram/delegation-layer/internal/admission/inspectionlifetime"
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/creationreport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchidentity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchmode"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchprovider"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcegate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorbind"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamproject"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamselection"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamwinner"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
)

func Dispatch(request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions) (result dispatchresult.DispatchResult) {
	return DispatchContext(context.Background(), request, options)
}

func DispatchContext(ctx context.Context, request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions) (result dispatchresult.DispatchResult) {
	result.Record = dispatchresult.DispatchRecordLookup(request.TaskID, false, nil)
	result.TaskID = request.TaskID
	root, cwd, brief, err := dispatchinput.Load(request)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchValidate, "validate-request", err)
	}
	result.Root = root
	if err = workspacedispatch.RequireManagedRunner(dispatchrequest.WorkspaceDispatchRequest(request)); err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchWorkspace, "prepare-workspace", err)
	}
	store, err := options.OpenTaskStore(root, true)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchOpenState, "open-state", err)
	}
	defer func() {
		result.StoreCleanup, result.StoreCloseError = admissioncleanup.CloseStore(store, result.Err())
	}()
	result.RootID = store.RootID
	id, err := dispatchidentity.Select(request)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchGenerateID, "generate-task-id", err)
	}
	result.TaskID = id
	request, err = teamselection.Resolve(ctx, request, options, store, id, cwd)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchValidate, "resolve-team-member", err)
	}
	gate, resourceErr := resourcegate.Open(ctx, request.Selection, options.ResourceOptions(), store, id)
	result.Resources = gate.Current()
	if resourceErr != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchResources, "check-resources", resourceErr)
	}
	// The managed workspace records this request's identity, so its mode is
	// settled first: every later retry then presents the same identity.
	request, result, defaulted, err := dispatchmode.Resolve(request, options, store, result)
	if err != nil {
		return result
	}
	if result, err = requireSendableBrief(request, store, brief.Bytes(), defaulted, result); err != nil {
		return result
	}
	managed, managedCwd, workspaceErr := workspaceadmission.PrepareDispatchContext(ctx, dispatchrequest.WorkspaceDispatchRequest(request), options.WorkspaceOptions(), store, id, cwd, brief.Bytes())
	if managed != nil {
		defer func() {
			finished := managed.FinishContext(ctx, store, result.Err(), result.RecordPresence() == dispatchresult.RecordCreated, admissioninspectionlifetime.RecoverInspectionLifetime)
			result.Workspace = &finished
		}()
	}
	if workspaceErr != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchWorkspace, "prepare-workspace", workspaceErr)
	}
	cwd = managedCwd
	if err = teamproject.Validate(ctx, request, options, cwd); err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchWorkspace, "validate-team-project", err)
	}
	if managed != nil {
		request.WorkspaceBinding = managed.Binding()
	}
	return dispatchPreparedContext(ctx, request, options, store, cwd, brief, gate, defaulted, result)
}

func dispatchPreparedContext(ctx context.Context, request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, store *taskdir.Store, cwd string, brief dispatchinput.Content, gate *resourcegate.Gate, defaulted bool, result dispatchresult.DispatchResult) dispatchresult.DispatchResult {
	var err error
	request, result, err = dispatchprovider.Resolve(request, options, store, cwd, brief.Bytes(), result)
	if err != nil {
		return result
	}
	result.Provider = request.Provider
	base, err := dispatchrequest.Build(store.RootID, result.TaskID, cwd, brief.Bytes(), request)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchValidate, "validate-request", err)
	}
	if defaulted {
		if err = interactionmode.CheckDefault(base, options.Catalog.ValidateRequest); err != nil {
			return dispatchresult.Failure(result, dispatchresult.DispatchValidate, "validate-request", err)
		}
	}
	base.Workspace = request.WorkspaceBinding
	base.Team = request.TeamContext.Clone()
	base.Remote = request.Remote.Clone()
	base.Origin = request.Origin.Clone()
	base.ConnectorContext = request.ConnectorContext.Clone()
	options, predecessorMeta, err := successorbind.Prepare(ctx, store, options, &base, request.ResumeTask)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchPredecessor, "resolve-predecessor", err)
	}
	result.TaskID = base.TaskID
	td, openErr := store.OpenTask(result.TaskID)
	if openErr == nil {
		result.Record = dispatchresult.RecordCreated
		if request.ResumeTask == "" {
			if err = teamwinner.RebaseExisting(td, &base, request.InteractionOmitted); err != nil {
				return dispatchresult.Failure(result, dispatchresult.DispatchOpenTask, "compare-team-request", errors.Join(err, td.Close()))
			}
		}
		result.Team = base.Team.Clone()
		existingOptions := existingtask.ExistingTaskOptions{
			Creation: options.Creation, Selection: request.Selection,
			RequestedBudget: request.Config.Budget, InteractionOmitted: request.InteractionOmitted, BriefPath: request.BriefPath,
		}
		existing := existingtask.DispatchLoadedContext(ctx, existingOptions, store, td, base, brief)
		result.Existing = &existing
		return result
	}
	if !task.RecordAbsent(openErr) {
		result.Record = dispatchresult.RecordUnknown
		return dispatchresult.Failure(result, dispatchresult.DispatchOpenTask, "open-task-record", openErr)
	}
	result.Record = dispatchresult.DispatchRecordLookup(request.TaskID, false, nil)
	creation, selection := successorscope.ForCreation(options.Creation, request.Selection, store.Root, predecessorMeta)
	selection, err = successorscope.ForAdmission(selection, store.Root, predecessorMeta)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchPredecessor, "resolve-continuation-supervisor", err)
	}
	created := taskcreation.CreateGatedContext(ctx, selection, creation, store, base, brief.Bytes(), request.BriefPath, gate)
	return creationreport.Project(ctx, request, options, store, base, created, gate, result)
}

// requireSendableBrief refuses a brief that the new task's settled mode cannot
// send, before a managed workspace is made for it. A task already saved under
// this ID is reused, whatever its brief holds. An automatic request without a
// mode passes: selection checks the brief against each provider's default.
func requireSendableBrief(request dispatchrequest.DispatchRequest, store *taskdir.Store, brief []byte, defaulted bool, result dispatchresult.DispatchResult) (dispatchresult.DispatchResult, error) {
	validate := func(r taskspec.TaskRecord) error {
		return providerpermission.ValidateBrief(brief, r.RequestedConfig.Interactive)
	}
	check := validate
	if defaulted {
		check = func(r taskspec.TaskRecord) error { return interactionmode.CheckDefault(r, validate) }
	}
	err := check(taskspec.TaskRecord{RequestedConfig: request.Config})
	if err == nil {
		return result, nil
	}
	_, exists, lookupErr := store.SavedRequest(result.TaskID)
	result.Record = dispatchresult.DispatchRecordLookup(request.TaskID, exists, lookupErr)
	if lookupErr != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchOpenTask, "open-task-record", lookupErr), lookupErr
	}
	if exists {
		return result, nil
	}
	return dispatchresult.Failure(result, dispatchresult.DispatchValidate, "validate-request", err), err
}
