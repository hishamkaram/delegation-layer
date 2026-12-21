package inspect

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionbinding"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionid"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// This derived replay view never becomes a new request. The canonical request
// retains its original marker and digests; selected worker changes still pass
// the existing managed-worker authorization before that request can be reused.
func inspectionReplayBinding(ctx context.Context, store *taskdir.Store, request taskspec.TaskRecord, candidate providercandidate.ProfileCandidate, current inspectioncontract.Binding) (binding inspectioncontract.Binding, resultErr error) {
	operation, err := inspectionid.LoadInspectionOperationContext(ctx, store, request)
	if err != nil {
		if task.RecordAbsent(err) {
			return current, nil
		}
		return inspectioncontract.Binding{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if err = inspectionbinding.ValidateInspectionCandidate(ctx, operation, request, candidate); err != nil {
		return inspectioncontract.Binding{}, err
	}
	return inspectionbinding.ReplayView(operation.Request().Binding, current), nil
}
