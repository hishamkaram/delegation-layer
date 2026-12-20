package operation

import (
	"context"
	"encoding/json"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/managedproof"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/observedproof"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/receiptread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/workerrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/stage"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RecordWorkerSuccess is called by the admission observer only after the bound
// supervisor reports the exact worker ended successfully. A worker cannot
// prove its own exit; result/completion records alone are insufficient.
func (o *Operation) RecordWorkerSuccess(id int64) error {
	return o.RecordWorkerSuccessContext(context.Background(), id)
}

// RecordWorkerSuccessContext records the independent supervisor success while
// honoring the caller's lifetime for every journal read and write.
func (o *Operation) RecordWorkerSuccessContext(ctx context.Context, id int64) error {
	return o.RecordWorkerExitContext(ctx, id, true)
}

// RecordWorkerExitContext preserves an independently observed terminal worker
// before its supervisor row can be removed. Completion alone is not exit proof.
func (o *Operation) RecordWorkerExitContext(ctx context.Context, id int64, succeeded bool) error {
	_, err := o.recordWorkerExit(ctx, id, succeeded, false)
	return err
}

// ObserveWorkerExitContext lets a queue observer wait for a successful
// worker's missing completion. An absent receipt or a failed publication
// is never that wait. Only a committed observation permits row maintenance.
func (o *Operation) ObserveWorkerExitContext(ctx context.Context, id int64, succeeded bool) (recorded bool, err error) {
	return o.recordWorkerExit(ctx, id, succeeded, true)
}

func (o *Operation) recordWorkerExit(ctx context.Context, id int64, succeeded, allowPending bool) (bool, error) {
	if o == nil || o.control == nil {
		return false, os.ErrClosed
	}
	// The observation binds the receipt's target and the completion's digest,
	// so one transaction reads them, proves them and then writes it.
	write := func(fn func(*taskdir.ControlTransaction) error) error { return o.write(ctx, fn) }
	recorded, err := taskdir.ControlValue(write, func(tx *taskdir.ControlTransaction) (bool, error) {
		receipt, err := receiptread.Read(tx, o.digest)
		if err != nil {
			return false, err
		}
		if receipt.NumericTaskID == nil || id != *receipt.NumericTaskID {
			return false, tx.Refuse(task.ErrEvidenceFault)
		}
		completionSHA256, err := observedproof.Digest(tx, o.completionSubject(), succeeded)
		if err != nil {
			if allowPending && succeeded && task.RecordAbsent(err) {
				return false, nil
			}
			return false, err
		}
		_, err = tx.Put(recordname.WorkerObservation, workerrecord.New(o.digest, completionSHA256, id, succeeded))
		return err == nil, err
	})
	return recorded || stage.OnlyStageCleanup(err), err
}

// ReadProof is observational: it requires local completion and a separately
// recorded successful supervisor observation, all bound to the same target.
// Callers still revalidate profile sources, auth expiry and runtime identities.
func (o *Operation) ReadProof() (json.RawMessage, error) {
	return o.ReadProofContext(context.Background())
}

// ReadProofContext reads the complete admission proof while honoring the
// caller's lifetime for every journal transaction.
func (o *Operation) ReadProofContext(ctx context.Context) (json.RawMessage, error) {
	result, succeeded, err := o.ReadWorkerResultContext(ctx)
	if err != nil {
		return nil, err
	}
	if !succeeded || result == nil || result.Reason != contract.ResultEligible {
		return nil, task.ErrEvidenceFault
	}
	return resultrecord.CanonicalFacts(*result, o.factsLimit())
}

// ReadWorkerResultContext reads terminal local evidence and its independent
// supervisor observation. It remains usable after the supervisor row is reaped.
func (o *Operation) ReadWorkerResultContext(ctx context.Context) (*contract.ResultRecord, bool, error) {
	if o == nil {
		return nil, false, task.ErrEvidenceFault
	}
	if o.request.Binding.WorkerExitProof == contract.WorkerExitProofGuardianWaitV1 {
		return managedproof.Read(ctx, o)
	}
	observation, err := o.readWorkerObservationContext(ctx)
	if err != nil {
		return nil, false, err
	}
	return observedproof.Read(ctx, observation, o.ReadCompletedContext)
}

func (o *Operation) readWorkerObservationContext(ctx context.Context) (contract.WorkerObservationRecord, error) {
	receipt, err := o.ReceiptContext(ctx)
	if err != nil {
		return contract.WorkerObservationRecord{}, err
	}
	observation, err := taskdir.ControlValue(o.reader(ctx), func(tx *taskdir.ControlTransaction) (contract.WorkerObservationRecord, error) {
		var observation contract.WorkerObservationRecord
		return observation, tx.Read(recordname.WorkerObservation, &observation)
	})
	if err != nil {
		return contract.WorkerObservationRecord{}, err
	}
	if err := workerrecord.Validate(observation, receipt, o.digest); err != nil {
		return contract.WorkerObservationRecord{}, err
	}
	return observation, nil
}
