// Package dispatchmode settles the interaction mode of one dispatch before its
// request is built.
package dispatchmode

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
)

// Resolve records the settled mode in the request and result. A caller that
// chose no mode gets the mode saved for this task ID, then ordinary under
// automatic provider selection, then the provider's default. fromDefault
// reports that only the provider's default made the request interactive. Such a
// request is refused here when its declared options cannot be interactive. The
// execution directory is not known yet, so the caller checks that part later.
func Resolve(request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, store *taskdir.Store, result dispatchresult.DispatchResult) (settled dispatchrequest.DispatchRequest, observed dispatchresult.DispatchResult, fromDefault bool, err error) {
	if request.InteractionOmitted {
		saved, exists, lookupErr := store.SavedRequest(result.TaskID)
		result.Record = dispatchresult.DispatchRecordLookup(request.TaskID, exists, lookupErr)
		if lookupErr != nil {
			return request, dispatchresult.Failure(result, dispatchresult.DispatchOpenTask, "open-task-record", lookupErr), false, lookupErr
		}
		fallback := exists && saved.RequestedConfig.Interactive
		if !exists && !request.Auto {
			fallback = options.Catalog.DefaultInteractive(request.Provider)
			fromDefault = fallback
		}
		request.Config.Interactive = interactionmode.Settle(request.Config.Interactive, true, fallback)
	}
	result.InteractionMode = interactionmode.Of(request.Config.Interactive)
	if fromDefault {
		declared := taskspec.TaskRecord{Provider: request.Provider, Mode: request.Config.Permission, RequestedConfig: request.Config}
		if err = interactionmode.CheckDefault(declared, options.Catalog.ValidateRequest); err != nil {
			return request, dispatchresult.Failure(result, dispatchresult.DispatchValidate, "validate-request", err), true, err
		}
	}
	return request, result, fromDefault, nil
}
