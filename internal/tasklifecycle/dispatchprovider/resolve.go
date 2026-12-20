package dispatchprovider

import (
	admissionselection "github.com/hishamkaram/delegation-layer/internal/admission/selection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
)

func Resolve(request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, store *taskdir.Store, cwd string, brief []byte, result dispatchresult.DispatchResult) (dispatchrequest.DispatchRequest, dispatchresult.DispatchResult, error) {
	if !request.Auto {
		return request, result, nil
	}
	provider, exists, err := persistedProviderForTask(store, result.TaskID)
	result.Record = dispatchresult.DispatchRecordLookup(request.TaskID, exists, err)
	if err != nil {
		return request, dispatchresult.Failure(result, dispatchresult.DispatchProviderLookup, "select-provider", err), err
	}
	if !exists {
		provider, err = admissionselection.SelectAutoProvider(options.StaticAdmission(), store.Root, store.RootID, result.TaskID, cwd, request.Config, brief, request.BudgetIntent)
	}
	request.Provider = provider
	if err != nil {
		result = dispatchresult.Failure(result, dispatchresult.DispatchProviderSelection, "select-provider", err)
	}
	return request, result, err
}
