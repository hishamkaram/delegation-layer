package remoteadmit

import (
	"context"
	"errors"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
)

// AdmitRemoteContext allows fresh work but requires the same proof of an
// existing request as reconciliation before the origin can record acceptance.
func AdmitRemoteContext(ctx context.Context, request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions) dispatchresult.DispatchResult {
	return remoteAdmissionResult(tasklifecycle.DispatchContext(ctx, request, options))
}

// ReconcileRemoteContext only recovers an existing matching immutable request.
// It never provisions a workspace, selects a replacement, or creates absent work.
func ReconcileRemoteContext(ctx context.Context, request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions) (result dispatchresult.DispatchResult) {
	result.Record = dispatchresult.RecordUnknown
	result.TaskID = request.TaskID
	root, cwd, brief, err := dispatchinput.LoadContent(request)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchValidate, "validate-request", err)
	}
	result.Root = root
	store, err := options.OpenTaskStore(root, false)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchOpenState, "open-state", err)
	}
	defer func() { result.StoreCleanup, result.StoreCloseError = admissioncleanup.CloseStore(store, result.Err()) }()
	result.RootID = store.RootID
	td, err := store.OpenTask(request.TaskID)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchOpenTask, "open-existing-remote-task", err)
	}
	saved, err := td.RecordedRequest()
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchOpenTask, "validate-remote-receipt", errors.Join(td.ProvePreparedRefusal(err), td.Close()))
	}
	config := request.Config
	if config.Budget == "" {
		// Historical remote intents retain their bytes. Only this existing-only
		// path may recover an omitted budget from the already admitted task.
		config.Budget = saved.RequestedConfig.Budget
	}
	candidate, err := admissionrequest.BuildRequest(store.RootID, request.TaskID, request.Provider, cwd, config, brief.Bytes(), nil)
	if err != nil {
		return dispatchresult.Failure(result, dispatchresult.DispatchValidate, "validate-request", errors.Join(err, td.Close()))
	}
	candidate.Remote = request.Remote.Clone()
	if saved.Remote == nil || !taskspec.CompareRequests(&candidate, saved) {
		return dispatchresult.Failure(result, dispatchresult.DispatchValidate, "compare-remote-request", prooferr.JoinOutcome(td.ProvePreparedConflict(task.ErrRequestConflict), td.Close()))
	}
	existing := existingtask.DispatchExistingContext(ctx, existingtask.ExistingTaskOptions{
		ExistingOnly: true, Creation: options.Creation, Selection: request.Selection, RequestedBudget: request.Config.Budget,
	}, store, td, candidate)
	result.Existing = &existing
	return remoteAdmissionResult(result)
}

// A local lookup can report a visible task directory. Remote acceptance
// requires a matching durable request, even when later queue repair fails.
// Fresh creation and partial-task repair retain their own creation verdict.
func remoteAdmissionResult(result dispatchresult.DispatchResult) dispatchresult.DispatchResult {
	if result.Existing != nil && result.Existing.Inspection != nil {
		result.Record = dispatchresult.RecordCreated
	} else if result.Record == dispatchresult.RecordCreated {
		result.Record = dispatchresult.RecordUnknown
	}
	return result
}
