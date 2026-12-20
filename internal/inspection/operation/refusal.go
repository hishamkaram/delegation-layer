package operation

import (
	"context"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// CompletePredecessorRefusalContext completes a prospective continuation's
// inspection as unavailable because the worker observed its immediate
// predecessor retired. The refusal, result and completion are published in
// one control transaction, refusal first, so a refusal is authoritative only
// beside the completed unavailable pair. The result vocabulary, completion
// classification and worker exit proof are unchanged.
func (o *Operation) CompletePredecessorRefusalContext(ctx context.Context, now time.Time) error {
	if o == nil || o.control == nil || now.IsZero() {
		return task.ErrEvidenceFault
	}
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	prior := o.request.Task.PriorSession
	if prior == nil || prior.PredecessorTaskID == "" || o.request.Task.RequestedConfig.Interactive {
		return task.ErrEvidenceFault
	}
	if o.Expired(now) {
		return contract.ErrAdmissionExpired
	}
	result, err := resultrecord.New(contract.ResultUnavailable, nil, o.digest, o.factsLimit())
	if err != nil {
		return err
	}
	refusal := contract.RefusalRecord{
		SchemaVersion:     task.SchemaVersion,
		RequestSHA256:     o.digest,
		Reason:            contract.RefusalPredecessorPruned,
		PredecessorTaskID: prior.PredecessorTaskID,
	}
	return o.completeWithRepairContext(ctx, contract.ResultUnavailable, result, now, &refusal)
}

// ReadPredecessorRefusalContext returns the worker's predecessor-pruned
// refusal for this exact request. It returns nil without error only when no
// refusal was recorded. A recorded refusal is returned only when it names
// this request's immediate predecessor and the completed result is a valid
// unavailable result for the same request; any other combination is an
// evidence fault, never an absent refusal.
func (o *Operation) ReadPredecessorRefusalContext(ctx context.Context) (*contract.RefusalRecord, error) {
	if o == nil || o.control == nil {
		return nil, os.ErrClosed
	}
	if ctx == nil {
		return nil, context.Canceled
	}
	refusal, err := taskdir.ControlValue(o.reader(ctx), func(tx *taskdir.ControlTransaction) (contract.RefusalRecord, error) {
		var refusal contract.RefusalRecord
		return refusal, tx.Read(recordname.Refusal, &refusal)
	})
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prior := o.request.Task.PriorSession
	if refusal.SchemaVersion != task.SchemaVersion || refusal.RequestSHA256 != o.digest ||
		refusal.Reason != contract.RefusalPredecessorPruned || prior == nil ||
		refusal.PredecessorTaskID == "" || refusal.PredecessorTaskID != prior.PredecessorTaskID {
		return nil, task.ErrEvidenceFault
	}
	result, _, err := o.ReadCompletedContext(ctx)
	// A failed proof says nothing about the pair; a retry repeats it.
	if err != nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	if result.Reason != contract.ResultUnavailable {
		return nil, task.ErrEvidenceFault
	}
	return &refusal, nil
}

// putRefusalBeforeResult creates the refusal only while the result is still
// unpublished, or verifies an identical refusal on replay. A refusal is never
// attached to an inspection that already completed without one.
func putRefusalBeforeResult(tx *taskdir.ControlTransaction, refusal contract.RefusalRecord) error {
	var existing contract.RefusalRecord
	refusalErr := tx.Read(recordname.Refusal, &existing)
	if refusalErr != nil && !task.RecordAbsent(refusalErr) {
		return refusalErr
	}
	if refusalErr != nil {
		var result contract.ResultRecord
		resultErr := tx.Read(recordname.Result, &result)
		if resultErr == nil {
			return tx.Refuse(task.ErrEvidenceFault)
		}
		if !task.RecordAbsent(resultErr) {
			return resultErr
		}
	}
	_, err := tx.Put(recordname.Refusal, refusal)
	return err
}
