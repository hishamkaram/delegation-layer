package operation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/completionread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/eligibility"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/receiptread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/startproof"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/upgradeproof"

	projected "github.com/hishamkaram/delegation-layer/internal/inspection/contract/projection"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/completionrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/stage"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// CheckLaunchPermission reads current canonical execution permission. Exact
// receipt replay remains historical evidence and cannot bypass this check.
func (o *Operation) CheckLaunchPermission(ctx context.Context) error {
	if o == nil || o.control == nil {
		return task.ErrEvidenceFault
	}
	records, err := o.controlLifetime(true)
	if err != nil {
		return err
	}
	return records.WithLifetimeLaunchPermissionContext(ctx, func(*taskdir.ControlTransaction) error { return nil })
}

// RecordReceipt records an exact numeric target only after the caller has
// reconciled this operation's immutable label, group and supervisor binding.
func (o *Operation) RecordReceipt(id int64) error {
	return o.RecordReceiptContext(context.Background(), id)
}

// RecordReceiptContext records an exact numeric target while honoring the
// caller's lifetime. A canceled caller cannot publish a receipt authority.
func (o *Operation) RecordReceiptContext(ctx context.Context, id int64) error {
	if o == nil || o.control == nil || id < 0 {
		return task.ErrEvidenceFault
	}
	record := contract.ReceiptRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: o.digest, NumericTaskID: &id}
	records, err := o.controlLifetime(true)
	if err != nil {
		return err
	}
	return records.WithLifetimeLaunchPermissionOrReplayContext(ctx, func(tx *taskdir.ControlTransaction) error {
		var existing contract.ReceiptRecord
		if readErr := tx.Read(recordname.Receipt, &existing); readErr != nil {
			return readErr
		}
		return tx.Verify(recordname.Receipt, record)
	}, func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(recordname.Receipt, record)
		return putErr
	})
}

// AuthorizeManagedWorkerUpgradeContext records that queue migration verified
// the saved worker as a managed executable. The immutable request remains the
// authority for the original worker identity.
func (o *Operation) AuthorizeManagedWorkerUpgradeContext(ctx context.Context) error {
	if o == nil || o.control == nil {
		return task.ErrEvidenceFault
	}
	if ctx == nil {
		return context.Canceled
	}
	if err := upgradeproof.CheckOwnership(o.request.Binding.RunnerOwnership); err != nil {
		return err
	}
	if err := o.requireActing(); err != nil {
		return err
	}
	record := upgradeproof.New(o.digest)
	_, err := o.control.PutContext(ctx, recordname.WorkerUpgrade, record)
	return err
}

// ManagedWorkerUpgradeAuthorizedContext reports whether queue migration
// durably authorized managed successors for this exact immutable request.
func (o *Operation) ManagedWorkerUpgradeAuthorizedContext(ctx context.Context) (bool, error) {
	if o == nil || o.control == nil {
		return false, os.ErrClosed
	}
	if ctx == nil {
		return false, context.Canceled
	}
	if err := upgradeproof.CheckOwnership(o.request.Binding.RunnerOwnership); err != nil {
		return false, err
	}
	record, err := taskdir.ControlValue(o.reader(ctx), upgradeproof.Read)
	return upgradeproof.Authorized(record, err, o.digest)
}

func (o *Operation) Receipt() (contract.ReceiptRecord, error) {
	return o.ReceiptContext(context.Background())
}

// ReceiptContext reads the saved numeric target within the caller's lifetime.
func (o *Operation) ReceiptContext(ctx context.Context) (contract.ReceiptRecord, error) {
	if o == nil || o.control == nil {
		return contract.ReceiptRecord{}, os.ErrClosed
	}
	return taskdir.ControlValue(o.reader(ctx), func(tx *taskdir.ControlTransaction) (contract.ReceiptRecord, error) {
		return receiptread.Read(tx, o.digest)
	})
}

// Complete persists result before completion using the shared create-once
// journal primitive. A failed completion write leaves an ineligible payload.
// The worker invokes this only after joining native and network work.
func (o *Operation) Complete(reason contract.ResultReason, facts json.RawMessage, now time.Time) error {
	return o.CompleteContext(context.Background(), reason, facts, now)
}

// CompleteContext persists the result and completion under the caller's
// authoritative lifetime. Replaying the same completion safely repairs a
// result whose completion record was not published by an earlier attempt.
func (o *Operation) CompleteContext(ctx context.Context, reason contract.ResultReason, facts json.RawMessage, now time.Time) error {
	if o == nil || o.control == nil || now.IsZero() {
		return task.ErrEvidenceFault
	}
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	result, err := resultrecord.New(reason, facts, o.digest, o.factsLimit())
	if err != nil {
		return err
	}
	if reason == contract.ResultEligible && o.Expired(now) {
		return contract.ErrAdmissionExpired
	}
	return o.completeWithRepairContext(ctx, reason, result, now, nil)
}

// completeWithRepairContext publishes result and completion, and an optional
// refusal before them, in one control transaction. A pair that is durable
// while a staged file an attempt published could not be removed returns a
// completedWithStageCleanupError, never an ordinary failure.
func (o *Operation) completeWithRepairContext(ctx context.Context, reason contract.ResultReason, result contract.ResultRecord, now time.Time, refusal *contract.RefusalRecord) error {
	published, err := o.completePreparedContext(ctx, reason, result, now, refusal, false)
	if err == nil {
		return nil
	}
	if published.completion && stage.OnlyStageCleanup(err) {
		return &completedWithStageCleanupError{cleanup: err}
	}
	if !published.result {
		return err
	}
	// Once result.json is durable, this operation owns resolving its paired
	// completion record. A caller deadline that expires between the two files
	// must not strand an otherwise valid result forever. The replay remains
	// create-once and rechecks start/stop authority; taskdir supplies the one
	// bounded persistence fallback for this recovery attempt. The repair
	// verifies the result the first attempt committed instead of staging it
	// again, so a stage that cannot be removed fails neither attempt.
	repaired, repairErr := o.completePreparedContext(context.WithoutCancel(ctx), reason, result, now, refusal, true)
	if repairErr == nil || (repaired.completion && stage.OnlyStageCleanup(repairErr)) {
		// The repair made the completion durable; a staged file either
		// attempt published but could not remove is still reported.
		if cleanup := errors.Join(stage.CleanupFaults(err), repairErr); cleanup != nil {
			return &completedWithStageCleanupError{cleanup: cleanup}
		}
		return nil
	}
	return errors.Join(err, repairErr)
}

// completedWithStageCleanupError is a completion whose result and completion
// records are proven durable, beside staged files an attempt published but
// could not remove. The completion stands; the cleanup is a diagnostic.
type completedWithStageCleanupError struct {
	cleanup error
}

func (e *completedWithStageCleanupError) Error() string {
	return "inspection completion is durable; " + e.cleanup.Error()
}

func (e *completedWithStageCleanupError) Unwrap() error { return e.cleanup }

// CompletionStageCleanup returns the staged-cleanup diagnostic when err is
// exactly a completion whose result and completion are proven durable, and
// nil otherwise: any other error, including one that joins such a completion
// with another fault, is a failed completion.
func CompletionStageCleanup(err error) error {
	var completed *completedWithStageCleanupError
	if !errors.As(err, &completed) || !stage.OnlyStageCleanup(err) {
		return nil
	}
	return completed.cleanup
}

// completionPublication reports which of a completion's records committed:
// created, or matched by an existing winner, with at most a staged-cleanup
// fault.
type completionPublication struct {
	result     bool
	completion bool
}

// completePreparedContext publishes the completion. With resultCommitted, a
// repair of an attempt that confirmed result.json, it verifies that exact
// result instead of staging it again.
func (o *Operation) completePreparedContext(ctx context.Context, reason contract.ResultReason, result contract.ResultRecord, now time.Time, refusal *contract.RefusalRecord, resultCommitted bool) (published completionPublication, resultErr error) {
	resultErr = o.write(ctx, func(tx *taskdir.ControlTransaction) error {
		if stopErr := eligibility.RejectStopped(tx, reason); stopErr != nil {
			return stopErr
		}
		if startErr := startproof.Require(tx, o.digest, o.deadline, now); startErr != nil {
			return startErr
		}
		if refusal != nil {
			if refusalErr := putRefusalBeforeResult(tx, *refusal); refusalErr != nil {
				return refusalErr
			}
		}
		completion, marshalErr := completionrecord.New(result, o.digest, now, reason)
		if marshalErr != nil {
			return tx.Refuse(marshalErr)
		}
		var existing contract.CompletionRecord
		if readErr := tx.Read(recordname.Completion, &existing); readErr == nil {
			if validationErr := completionrecord.Validate(existing, result, o.digest, o.request.CreatedAt, o.deadline); validationErr != nil {
				return tx.Refuse(validationErr)
			}
			completion = existing
		} else if !task.RecordAbsent(readErr) {
			return readErr
		}
		var publishErr error
		published.result, publishErr = publishResult(tx, result, resultCommitted)
		if publishErr != nil {
			// A result confirmed beside only a cleanup fault is published;
			// the caller's bounded repair completes its pair.
			return publishErr
		}
		_, putErr := tx.Put(recordname.Completion, completion)
		published.completion = stage.PutCommitted(putErr)
		return putErr
	})
	return published, resultErr
}

// publishResult puts result.json and reports whether it is confirmed. A
// repair whose earlier attempt confirmed it verifies that exact record
// instead of staging it again, so a stage that cannot be removed does not
// fail the repair before its completion.
func publishResult(tx *taskdir.ControlTransaction, result contract.ResultRecord, resultCommitted bool) (bool, error) {
	if resultCommitted {
		err := tx.Verify(recordname.Result, result)
		return err == nil, err
	}
	_, err := tx.Put(recordname.Result, result)
	return stage.PutCommitted(err), err
}

// ReadCompleted returns only internally consistent, completed local evidence.
// The caller must separately observe a matching successful supervisor job
// before treating eligible facts as admission proof. This method never launches.
func (o *Operation) ReadCompleted() (contract.ResultRecord, contract.CompletionRecord, error) {
	return o.ReadCompletedContext(context.Background())
}

// ReadCompletedContext returns internally consistent, completed local evidence
// while honoring the caller's lifetime for the journal transaction.
func (o *Operation) ReadCompletedContext(ctx context.Context) (contract.ResultRecord, contract.CompletionRecord, error) {
	if o == nil || o.control == nil {
		return contract.ResultRecord{}, contract.CompletionRecord{}, os.ErrClosed
	}
	completed, err := taskdir.ControlValue(o.reader(ctx), func(tx *taskdir.ControlTransaction) (completedEvidence, error) {
		result, completion, readErr := o.completionSubject().Read(tx)
		if readErr != nil {
			return completedEvidence{}, readErr
		}
		return completedEvidence{result: result, completion: completion}, nil
	})
	return completed.result, completed.completion, err
}

// completedEvidence is the completed local evidence of one transaction,
// returned only once that transaction is proven.
type completedEvidence struct {
	result     contract.ResultRecord
	completion contract.CompletionRecord
}

func (o *Operation) factsLimit() int {
	return projected.FactsLimit(o.request.Binding.DefinitionRevision)
}

func (o *Operation) completionSubject() completionread.Subject {
	return completionread.Subject{
		OperationID: o.request.IdentityID(), Digest: o.digest, CreatedAt: o.request.CreatedAt,
		Deadline: o.deadline, FactsLimit: o.factsLimit(),
	}
}
