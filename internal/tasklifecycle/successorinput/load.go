package successorinput

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/briefinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priorresolution"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorguard"
)

func LoadContinuationInput(root string, a dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions) (req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte, resultErr error) {
	return LoadContinuationInputContext(context.Background(), root, a, options)
}

func LoadContinuationInputContext(ctx context.Context, root string, a dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions) (req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte, resultErr error) {
	req, meta, brief, err := loadContinuationPredecessorContext(ctx, root, a.TaskID, options)
	if err != nil {
		return req, meta, brief, err
	}
	brief, err = Brief(a, brief)
	if err != nil {
		return nil, nil, nil, err
	}
	return req, meta, brief, nil
}

// The predecessor store owns record, ownership and inherited-brief validation.
// Join all owned closes before a caller override can be read or classified.
func loadContinuationPredecessorContext(ctx context.Context, root, id string, options dispatchscope.DispatchOptions) (req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte, resultErr error) {
	return loadSelectedContinuationPredecessorContext(ctx, root, &dispatchrequest.DispatchRequest{TaskID: id}, options, nil, observePredecessor)
}

type predecessorRead uint8

const (
	observePredecessor predecessorRead = iota
	provePredecessor
)

// Passive lookups consume no admission authority. Acting reads must prove
// the records they rely on, including on an early refusal.
func (reading predecessorRead) finish(td *taskdir.TaskDir, err error) error {
	if reading == observePredecessor {
		return err
	}
	return td.ProvePreparedRead(err)
}

// LoadForAdmission validates the successor's selected predecessor under the
// connector guard and proves the records before any workspace effects.
func LoadForAdmission(ctx context.Context, root string, request *dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, selection *connectorselect.TaskSelection) (*taskspec.TaskRecord, *taskmeta.MetaRecord, []byte, error) {
	return loadSelectedContinuationPredecessorContext(ctx, root, request, options, selection, provePredecessor)
}

func loadSelectedContinuationPredecessorContext(ctx context.Context, root string, request *dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions, selection *connectorselect.TaskSelection, reading predecessorRead) (req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte, resultErr error) {
	store, err := options.OpenTaskStore(root, false)
	if err != nil {
		return nil, nil, nil, err
	}
	var guard *taskdir.ConnectorControlGuard
	if selection != nil {
		var guardErr error
		guard, _, guardErr = store.BorrowConnectorTaskMutationContext(ctx, request.TaskID, *selection)
		if guardErr != nil {
			return nil, nil, nil, prooferr.JoinOutcome(guardErr, store.Close())
		}
	}
	td, err := priorresolution.OpenContext(ctx, store, request.TaskID)
	if err != nil {
		return nil, nil, nil, errors.Join(err, store.Close())
	}
	defer func() {
		if guard != nil {
			resultErr = prooferr.JoinOutcome(resultErr, guard.Validate(ctx))
			if resultErr != nil {
				req, meta, brief = nil, nil, nil
			}
		}
		resultErr = prooferr.JoinOutcome(resultErr, td.Close(), store.Close())
	}()
	req, meta, err = td.PreparedRecords()
	if err != nil {
		return nil, nil, nil, store.ClassifyTaskAbsence(ctx, request.TaskID, reading.finish(td, err))
	}
	if selection != nil {
		binding, bindingErr := successorguard.Binding(req.ConnectorContext, request.ConnectorContext)
		if bindingErr != nil {
			return nil, nil, nil, td.ProvePreparedConflict(bindingErr)
		}
		request.ConnectorContext = binding
	}
	ownership, err := supervisorrunneridentity.RunnerOwnershipForTaskContext(ctx, root, td, meta)
	if err == nil {
		brief, err = td.ReadBrief()
	}
	// ReadBrief itself rechecks the guards. Prove once after the last
	// acting read, before returning inputs usable for workspace recovery.
	if err = reading.finish(td, err); err != nil {
		return nil, nil, nil, err
	}
	if meta != nil && meta.RunnerOwnership == "" && ownership == taskmeta.RunnerOwnershipManaged {
		migratedMeta := *meta
		migratedMeta.RunnerOwnership = taskmeta.RunnerOwnershipManaged
		meta = &migratedMeta
	}
	return req, meta, brief, nil
}

// An absent override inherits the already validated bytes. Explicit input uses
// the same source exclusivity and limits as ordinary dispatch.
func Brief(request dispatchrequest.DispatchRequest, inherited []byte) ([]byte, error) {
	if request.BriefPath == "" && request.BriefBytes == nil {
		return inherited, nil
	}
	return briefinput.ReadBriefInput(request.BriefPath, request.BriefBytes)
}

func LoadPrior(ctx context.Context, root, id string, options dispatchscope.DispatchOptions) (prior *taskspec.PriorSession, source sessionref.ContinuationSessionSource, resultErr error) {
	store, err := options.OpenTaskStore(root, false)
	if err != nil {
		return nil, "", err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	td, err := priorresolution.OpenContext(ctx, store, id)
	if err != nil {
		return nil, "", err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	predecessor, _, err := td.PreparedRecords()
	if err != nil {
		return nil, "", td.ProvePreparedRefusal(err)
	}
	prior, source, err = sessionref.ResolveContinuationSession(td, predecessor)
	if err != nil {
		return nil, "", td.ProvePreparedRefusal(err)
	}
	return prior, source, nil
}
