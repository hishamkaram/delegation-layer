package managedproof

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/dependency"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// Reader is the read-only view of one operation used by the guardian exit proof.
type Reader interface {
	lifetimeread.Reader
	ReadLifetimeUnlaunchedContext(context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error)
	ReceiptContext(context.Context) (contract.ReceiptRecord, error)
	ReadCompletedContext(context.Context) (contract.ResultRecord, contract.CompletionRecord, error)
}

// Read derives managed exit authority from the
// guardian-owned worker completion disposition and independently validated
// empty-scope termination. Queue state is absent from this proof path.
func Read(ctx context.Context, o Reader) (*contract.ResultRecord, bool, error) {
	if err := requireLaunchReceipt(ctx, o); err != nil {
		return nil, false, err
	}
	evidence, err := lifetimeread.LoadEvidence(ctx, o)
	if err != nil {
		return nil, false, err
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return nil, false, err
	}
	if !closure.Closed() {
		if evidence.WorkerWait == nil {
			return nil, false, os.ErrNotExist
		}
		if evidence.Termination == nil {
			// A started worker without a recorded identity publishes its exact
			// Wait before the guardian proves the scope empty, so that
			// termination is still pending. Every other Wait follows its
			// termination.
			if lifetimerecord.LifetimeWorkerWaitIsUnbound(evidence.WorkerWait) {
				return nil, false, os.ErrNotExist
			}
			return nil, false, dependency.Classify(os.ErrNotExist)
		}
		return nil, false, task.ErrEvidenceFault
	}
	if closure.Kind != lifetimeclosure.LifetimeClosureRegisteredNative {
		// Positive absence permits lifecycle recovery, never an eligible
		// inspection result or a fabricated worker exit status.
		return nil, false, nil
	}
	waitRecord, termination := evidence.WorkerWait, evidence.Termination
	if lifetimerecord.LifetimeWorkerWaitProvesNotStarted(waitRecord) {
		return managedWorkerFailureResult(termination.Cause)
	}
	if !lifetimerecord.LifetimeWorkerWaitIsQualified(waitRecord) {
		if waitRecord.Result == lifetimerecord.LifetimeWorkerWaitSuccess {
			return nil, false, task.ErrEvidenceFault
		}
		return managedWorkerFailureResult(termination.Cause)
	}
	return started(ctx, o, waitRecord, termination.Cause)
}

func requireLaunchReceipt(ctx context.Context, o Reader) error {
	if ctx == nil {
		return context.Canceled
	}
	fence, err := o.ReadLifetimeUnlaunchedContext(ctx)
	if err == nil && fence != nil {
		return contract.ErrAdmissionExpired
	}
	if err != nil && !task.RecordAbsent(err) {
		return err
	}
	receipt, err := o.ReceiptContext(ctx)
	if err != nil {
		return err
	}
	if receipt.NumericTaskID == nil {
		return task.ErrEvidenceFault
	}
	return nil
}

func started(ctx context.Context, o Reader, waitRecord *lifetimerecord.LifetimeWorkerWaitRecord, terminationCause string) (*contract.ResultRecord, bool, error) {
	worker, err := o.ReadLifetimeWorkerContext(ctx)
	if err != nil {
		return nil, false, dependency.Classify(err)
	}
	workerDigest, err := workerDigestOf(worker)
	if err != nil || waitRecord.WorkerSHA256 == "" || waitRecord.WorkerSHA256 != workerDigest || waitRecord.ChildPID != worker.PID {
		return nil, false, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	if !lifetimerecord.LifetimeWorkerWaitAdmitsSuccess(waitRecord) {
		return managedWorkerFailureResult(terminationCause)
	}
	result, _, err := o.ReadCompletedContext(ctx)
	if err != nil {
		return nil, false, dependency.Classify(err)
	}
	if result.Reason != contract.ResultEligible {
		return nil, false, task.ErrEvidenceFault
	}
	return &result, true, nil
}

func managedWorkerFailureResult(terminationCause string) (*contract.ResultRecord, bool, error) {
	if terminationCause == lifetimerecord.LifetimeTerminationBudget {
		return nil, false, contract.ErrAdmissionExpired
	}
	return nil, false, nil
}

func workerDigestOf(record *lifetimerecord.LifetimeWorkerRecord) (string, error) {
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}
