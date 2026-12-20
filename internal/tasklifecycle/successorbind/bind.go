package successorbind

import (
	"context"
	"errors"

	admissioncontinuation "github.com/hishamkaram/delegation-layer/internal/admission/continuation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priorresolution"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorrequest"
)

func Prepare(ctx context.Context, store *taskdir.Store, options dispatchscope.DispatchOptions, request *taskspec.TaskRecord, predecessorID string) (dispatchscope.DispatchOptions, *taskmeta.MetaRecord, error) {
	if predecessorID == "" {
		return options, nil, nil
	}
	next := *request
	continuationOptions, predecessor, meta, err := continuationOptionsForTask(ctx, store, options, predecessorID, &next)
	if err != nil {
		return options, nil, err
	}
	candidate := admissioncontinuation.ContinuationCandidate{
		Request:            next,
		InheritedConnector: request.ConnectorContext == nil && next.ConnectorContext != nil,
	}
	prior, err := priorresolution.ResolveCandidate(ctx, store, priorresolution.PredecessorOptions{Admission: continuationOptions.StaticAdmission(), Supervisor: continuationOptions.Creation.Admission.Supervisor}, candidate, predecessorID)
	if err != nil {
		return options, nil, err
	}
	next.PriorSession = prior
	next.Team = predecessor.Team.Clone()
	*request = next
	return continuationOptions, meta, nil
}

func ContinuationOptionsForTask(store *taskdir.Store, options dispatchscope.DispatchOptions, id string) (dispatchscope.DispatchOptions, *taskmeta.MetaRecord, error) {
	result, _, meta, err := continuationOptionsForTask(context.Background(), store, options, id, nil)
	return result, meta, err
}

// A nil successor requests only an option lookup. Dispatch validates its
// successor while the directory that supplied the records is still open.
func continuationOptionsForTask(ctx context.Context, store *taskdir.Store, options dispatchscope.DispatchOptions, id string, successor *taskspec.TaskRecord) (result dispatchscope.DispatchOptions, predecessor *taskspec.TaskRecord, predecessorMeta *taskmeta.MetaRecord, resultErr error) {
	result = options
	td, err := priorresolution.OpenContext(ctx, store, id)
	if err != nil {
		return options, nil, nil, continuationfailure.WithReason(continuationfailure.PredecessorRecordsUnavailable, err)
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	predecessor, meta, err := td.PreparedRecords()
	if err != nil {
		if successor != nil {
			err = td.ProvePreparedRefusal(err)
		}
		return options, nil, nil, continuationfailure.WithReason(continuationfailure.PredecessorRecordsUnavailable, err)
	}
	if meta == nil {
		return options, nil, nil, continuationfailure.WithReason(continuationfailure.PredecessorRecordsUnavailable, errors.New("continuation unavailable: predecessor metadata is not recorded"))
	}
	if options.ContinuationProfiles == nil {
		return options, nil, nil, continuationfailure.WithReason(continuationfailure.ProfilesUnavailable, task.ErrEvidenceFault)
	}
	result.Creation.Admission.Profiles = options.ContinuationProfiles(*meta, options.Creation.Admission.Profiles.Environment())
	if successor != nil {
		if err = bindDispatchPredecessor(td, predecessor, meta, successor); err != nil {
			return options, nil, nil, err
		}
	}
	return result, predecessor, meta, nil
}

func bindDispatchPredecessor(td *taskdir.TaskDir, predecessor *taskspec.TaskRecord, meta *taskmeta.MetaRecord, successor *taskspec.TaskRecord) error {
	binding, err := admissioncontinuation.ContinuationConnectorContext(predecessor.ConnectorContext, successor.ConnectorContext)
	if err != nil {
		return continuationfailure.WithReason(continuationfailure.ValidationFailed, td.ProvePreparedConflict(err))
	}
	if err = successorrequest.ValidateContinuationEnvironment(meta); err != nil {
		return continuationfailure.WithReason(continuationfailure.PredecessorEnvironmentUnrecorded, td.ProvePreparedConflict(err))
	}
	successor.ConnectorContext = binding
	if successor.RequestedConfig.OutputSilenceTimeout == "" {
		successor.RequestedConfig.OutputSilenceTimeout = predecessor.RequestedConfig.OutputSilenceTimeout
	}
	return nil
}
