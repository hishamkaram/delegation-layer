package dispatchprovider

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	admissionselection "github.com/hishamkaram/delegation-layer/internal/admission/selection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
)

// Resolve picks the provider of an automatic request, and with it the mode when
// the caller chose none and nothing settled it before. A task saved under this
// ID, even since the mode was looked up, supplies both.
func Resolve(request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, store *taskdir.Store, cwd string, brief []byte, result dispatchresult.DispatchResult) (dispatchrequest.DispatchRequest, dispatchresult.DispatchResult, error) {
	if !request.Auto {
		return request, result, nil
	}
	choice, exists, err := persistedChoice(store, result.TaskID)
	result.Record = dispatchresult.DispatchRecordLookup(request.TaskID, exists, err)
	if err != nil {
		return request, dispatchresult.Failure(result, dispatchresult.DispatchProviderLookup, "select-provider", err), err
	}
	if !exists {
		choice, err = admissionselection.SelectAutoProvider(options.StaticAdmission(), admissionselection.Request{
			Root: store.Root, RootID: store.RootID, TaskID: result.TaskID, Cwd: cwd,
			Config: request.Config, InteractionUnsettled: result.InteractionMode == "", Brief: brief, BudgetIntent: request.BudgetIntent,
		})
		if err != nil {
			return request, dispatchresult.Failure(result, dispatchresult.DispatchProviderSelection, "select-provider", err), err
		}
	}
	request.Provider = choice.Provider
	request.Config.Interactive = interactionmode.Settle(request.Config.Interactive, request.InteractionOmitted, choice.Interactive)
	result.InteractionMode = interactionmode.Of(request.Config.Interactive)
	return request, result, nil
}
