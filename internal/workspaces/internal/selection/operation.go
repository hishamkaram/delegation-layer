// Package selection selects the unique recoverable workspace action and ranks its verified evidence.
package selection

import (
	"context"
	"errors"
	"os"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
)

type State uint8

const (
	ClosedFailure State = iota + 1
	ClosedSuccess
	Unfinished
)

// Deadlines are not attempt order: a shorter retry can follow a longer failed
// attempt. The unique unfinished helper owns recovery; once all helpers close,
// a successful candidate takes precedence over a closed failed attempt.
func Latest(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, kind string, subject usecontract.Subject) (latest *workspaceoperation.Operation, resultErr error) {
	return latestWorkspaceOperationWithClosure(ctx, store, resource, kind, subject, wsclosure.OperationClosed)
}

type workspaceActionClosureReader func(context.Context, *workspaceoperation.Operation) (guardianclosure.ClosureProof, error)

func latestWorkspaceOperationWithClosure(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, kind string, subject usecontract.Subject, readClosure workspaceActionClosureReader) (latest *workspaceoperation.Operation, resultErr error) {
	ids, err := resource.OperationIDs(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil && latest != nil {
			resultErr = errors.Join(resultErr, latest.Close())
			latest = nil
		}
	}()
	var latestRank State
	for _, id := range ids {
		operation, rank, loadErr := readWorkspaceActionOperationWithClosure(ctx, store, resource, id, kind, subject, readClosure)
		if loadErr != nil {
			return latest, loadErr
		}
		if operation == nil {
			continue
		}
		latest, latestRank, err = selectWorkspaceActionOperation(latest, operation, latestRank, rank)
		if err != nil {
			return latest, err
		}
	}
	if latest == nil {
		return nil, os.ErrNotExist
	}
	return latest, nil
}

func selectWorkspaceActionOperation(previous, current *workspaceoperation.Operation, previousState, currentState State) (*workspaceoperation.Operation, State, error) {
	if currentState == Unfinished && previousState == Unfinished {
		return previous, previousState, prooferr.Classify(task.ErrEvidenceFault, current.Close())
	}
	if currentState <= previousState {
		return previous, previousState, current.Close()
	}
	if previous != nil {
		if err := previous.Close(); err != nil {
			return previous, previousState, errors.Join(err, current.Close())
		}
	}
	return current, currentState, nil
}

func readWorkspaceActionOperationWithClosure(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, id, kind string, subject usecontract.Subject, readClosure workspaceActionClosureReader) (*workspaceoperation.Operation, State, error) {
	operation, err := workspaceoperation.LoadOperation(ctx, store, id)
	if err != nil {
		return nil, 0, err
	}
	request := operation.Request()
	if request.WorkspaceID != resource.Request().WorkspaceID || (request.Kind == kind && request.Subject != subject) {
		return nil, 0, prooferr.Classify(taskfault.ErrIdentityMismatch, operation.Close())
	}
	if request.Kind != kind {
		return nil, 0, operation.Close()
	}
	rank, err := workspaceActionOperationRankWithClosure(ctx, operation, readClosure)
	if err != nil {
		return nil, 0, errors.Join(err, operation.Close())
	}
	return operation, rank, nil
}

// Rank keeps historical ranking for existing kinds. A
// checkpoint helper ranks as a success only with the strict checkpoint
// closure qualification, never from a successful result alone.
func Rank(ctx context.Context, operation *workspaceoperation.Operation) (State, error) {
	return workspaceActionOperationRankWithClosure(ctx, operation, wsclosure.OperationClosed)
}

func workspaceActionOperationRankWithClosure(ctx context.Context, operation *workspaceoperation.Operation, readClosure workspaceActionClosureReader) (State, error) {
	proof, err := readClosure(ctx, operation)
	if err != nil {
		if wspending.PendingError(err) {
			return Unfinished, nil
		}
		return 0, err
	}
	result, err := operation.Result(ctx)
	if task.RecordAbsent(err) {
		return ClosedFailure, nil
	}
	if err != nil {
		return 0, err
	}
	if result.Status == "succeeded" && wsclosure.AdmitsSuccess(proof) &&
		(!wsbinding.CheckpointOperationKind(operation.Request().Kind) || wsclosure.CheckpointQualified(proof)) {
		return ClosedSuccess, nil
	}
	return ClosedFailure, nil
}
