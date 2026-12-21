package custodypass

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	"github.com/hishamkaram/delegation-layer/internal/app/custodypass/internal/coordinator"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	remotecapture "github.com/hishamkaram/delegation-layer/internal/remote/payload/capture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ReleaseClosed(ctx context.Context, root string, report func(error)) (resultErr error) {
	store, err := taskdir.OpenStoreWithPredicatesContext(ctx, root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	ids, err := store.TaskIDs(ctx)
	if err != nil {
		return err
	}
	return coordinator.Release(ctx, ids, func(ctx context.Context, id string) error {
		return store.DropRetiredTaskFailure(ctx, id, releaseStoredTaskCustody(ctx, store, id, report))
	})
}

func releaseStoredTaskCustody(ctx context.Context, store *taskdir.Store, id string, report func(error)) (resultErr error) {
	td, err := store.OpenTask(id)
	if task.RecordAbsent(err) {
		// Task creation opens its locks before any lifetime record, so a
		// partially created directory holds no custody.
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	releaseErr := custody.Release(ctx, td, report)
	request, readErr := td.RecordedRequest()
	if readErr != nil {
		return errors.Join(releaseErr, readErr)
	}
	if request.Remote == nil || len(request.Remote.OutputPaths) == 0 {
		return releaseErr
	}
	// Capture proves the closure durable before it acts; a closure still
	// pending is refused before any barrier and leaves nothing to capture.
	_, captureErr := remotecapture.CaptureOutputs(ctx, store, td)
	if guardianclosure.ProofPendingOnly(captureErr) {
		return releaseErr
	}
	return errors.Join(releaseErr, captureErr)
}
