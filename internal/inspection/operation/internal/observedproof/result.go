package observedproof

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/dependency"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/workerrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// Read binds a validated worker observation to its exact local completion.
// A failed worker may have exited before publishing a completion.
func Read(ctx context.Context, observation contract.WorkerObservationRecord, completed func(context.Context) (contract.ResultRecord, contract.CompletionRecord, error)) (*contract.ResultRecord, bool, error) {
	if observation.State == workerrecord.Failed && observation.CompletionSHA256 == "" {
		return nil, false, nil
	}
	if taskdigest.ValidateSHA256(observation.CompletionSHA256) != nil {
		return nil, false, task.ErrEvidenceFault
	}
	result, completion, err := completed(ctx)
	if err != nil {
		return nil, false, dependency.Classify(err)
	}
	data, err := controlrecord.MarshalCanonical(completion)
	if err != nil {
		return nil, false, task.ErrEvidenceFault
	}
	if observation.CompletionSHA256 != taskdigest.ComputeSHA256(data) {
		return nil, false, task.ErrEvidenceFault
	}
	succeeded := observation.State == workerrecord.Succeeded
	if succeeded && result.Reason != contract.ResultEligible {
		return nil, false, task.ErrEvidenceFault
	}
	return &result, succeeded, nil
}
