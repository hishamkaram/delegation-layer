package inspectionrecord

import (
	"context"
	"errors"

	admissioninspectionid "github.com/hishamkaram/delegation-layer/internal/admission/inspectionid"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Load(store *taskdir.Store, taskID string) (*inspectionop.Operation, error) {
	// Loading cannot know the persisted revision until request.json is read.
	// Use the largest supported inspection window, then let the loaded immutable
	// deadline govern every action that follows.
	ctx, cancel := context.WithTimeout(context.Background(), inspectioncontract.ModelDiscoveryTimeout)
	defer cancel()
	operation, err := inspectionop.LoadOperationContext(ctx, store, taskID)
	if err != nil {
		return nil, err
	}
	identity, err := admissioninspectionid.OperationID(ctx, store, operation.Request().Task)
	if err != nil || identity != operation.Request().IdentityID() {
		return nil, prooferr.Classify(taskfault.ErrIdentityMismatch, err, operation.Close())
	}
	return operation, nil
}

func Meta(store *taskdir.Store, taskID string) (meta *metarecord.MetaRecord, resultErr error) {
	td, err := store.OpenTask(taskID)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	_, meta, resultErr = td.PreparedRecords()
	return meta, resultErr
}
