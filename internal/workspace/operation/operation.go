// Package operation owns a supervised workspace helper journal and its submission permit.
package operation

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	resultpolicy "github.com/hishamkaram/delegation-layer/internal/workspace/operation/internal/result"
)

// Operation binds a workspace helper to the shared control-lifetime journal.
// It owns storage handles, not process-lifetime decisions.
type Operation struct {
	*taskdir.ControlLifetime
	control  *taskdir.ControlDir
	request  contract.OperationRequest
	digest   string
	deadline time.Time
	// reading is what this handle's read methods do with the records they
	// read. The zero value proves them; only a report handle observes.
	reading taskdir.ControlReading
	// borrowed marks a Reporting view, whose control its origin closes.
	borrowed bool
}

// OpenOperation creates or verifies the exact request. It never renews a
// deadline, overwrites an existing winner, or grants process-start authority.
func OpenOperation(ctx context.Context, store *taskdir.Store, request contract.OperationRequest) (operation *Operation, resultErr error) {
	deadline, err := contract.ValidateOperation(request, store.RootID)
	if err != nil {
		return nil, err
	}
	control, err := store.OpenWorkspaceOperation(ctx, request.OperationID, true)
	if err != nil {
		return nil, err
	}
	defer func() {
		if operation == nil {
			resultErr = errors.Join(resultErr, control.Close())
		}
	}()
	err = control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(operationRequestName, request)
		if putErr != nil {
			return putErr
		}
		return tx.Verify(operationRequestName, request)
	})
	if err != nil {
		return nil, err
	}
	return newOperation(control, request, deadline)
}

// LoadOperation opens only an existing canonical operation request.
func LoadOperation(ctx context.Context, store *taskdir.Store, id string) (*Operation, error) {
	return loadOperation(ctx, store, id, taskdir.ProveControlReads)
}

func loadOperation(ctx context.Context, store *taskdir.Store, id string, reading taskdir.ControlReading) (operation *Operation, resultErr error) {
	control, err := store.OpenWorkspaceOperation(ctx, id, false)
	if err != nil {
		return nil, err
	}
	defer func() {
		if operation == nil {
			resultErr = errors.Join(resultErr, control.Close())
		}
	}()
	type requestRead struct {
		request  contract.OperationRequest
		deadline time.Time
	}
	read, err := wrecord.ReadValue(ctx, control, reading, func(tx *taskdir.ControlTransaction) (requestRead, error) {
		request, deadline, readErr := readOperationRequestTx(tx, store.RootID, id)
		return requestRead{request: request, deadline: deadline}, readErr
	})
	if err != nil {
		return nil, err
	}
	operation, err = newOperation(control, read.request, read.deadline)
	if err != nil {
		return nil, err
	}
	operation.reading = reading
	return operation, nil
}

func readOperationRequestTx(tx *taskdir.ControlTransaction, rootID, id string) (contract.OperationRequest, time.Time, error) {
	var request contract.OperationRequest
	if err := tx.Read(operationRequestName, &request); err != nil {
		return request, time.Time{}, err
	}
	deadline, err := contract.ValidateOperation(request, rootID)
	if err != nil || request.OperationID != id {
		return request, time.Time{}, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	if err = tx.Verify(operationRequestName, request); err != nil {
		return request, time.Time{}, err
	}
	return request, deadline, nil
}

func newOperation(control *taskdir.ControlDir, request contract.OperationRequest, deadline time.Time) (*Operation, error) {
	data, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		return nil, err
	}
	digest := taskdigest.ComputeSHA256(data)
	journal, err := taskdir.NewControlLifetime(control, request.RootID, request.OperationID, lifetimerecord.LifetimeOwnerWorkspace, digest, deadline)
	if err != nil {
		return nil, err
	}
	return &Operation{ControlLifetime: journal, control: control, request: cloneOperationRequest(request), digest: digest, deadline: deadline}, nil
}

func (o *Operation) Request() contract.OperationRequest {
	return cloneOperationRequest(o.request)
}

// cloneOperationRequest detaches every nested slice and pointer, so neither
// the caller's input nor a returned request can alias the retained request
// whose canonical bytes produced the operation digest.
func cloneOperationRequest(request contract.OperationRequest) contract.OperationRequest {
	request.Arguments = slices.Clone(request.Arguments)
	if request.Checkpoint != nil {
		selection := *request.Checkpoint
		if selection.CwdIdentity != nil {
			identity := *selection.CwdIdentity
			selection.CwdIdentity = &identity
		}
		request.Checkpoint = &selection
	}
	return request
}

func (o *Operation) Digest() string      { return o.digest }
func (o *Operation) Deadline() time.Time { return o.deadline }

// Close releases the journal this handle opened. A borrowed report view
// refuses: its origin still uses that journal.
func (o *Operation) Close() error {
	if o.borrowed {
		return wrecord.ErrReportHandle
	}
	return o.control.Close()
}

// CheckLaunchPermission reads current canonical permission without accepting a
// historical receipt as execution authority. No external effect runs under the
// lifetime transaction.
func (o *Operation) CheckLaunchPermission(ctx context.Context) error {
	return o.WithLifetimeLaunchPermissionContext(ctx, func(*taskdir.ControlTransaction) error { return nil })
}

func (o *Operation) RecordReceipt(ctx context.Context, id int64) error {
	if err := wrecord.RequireActing(o.reading); err != nil {
		return err
	}
	if id < 0 {
		return taskfault.ErrIdentityMismatch
	}
	record := contract.Receipt{SchemaVersion: task.SchemaVersion, RequestSHA256: o.digest, NumericTaskID: id}
	return o.WithLifetimeLaunchPermissionOrReplayContext(ctx, func(tx *taskdir.ControlTransaction) error {
		var existing contract.Receipt
		if err := tx.Read("receipt.json", &existing); err != nil {
			return err
		}
		return tx.Verify("receipt.json", record)
	}, func(tx *taskdir.ControlTransaction) error {
		_, err := tx.Put("receipt.json", record)
		return err
	})
}

// TryAcquireLifetimeOwner forwards a nonnil partial lease on failed unwind.
// Such a result owns cleanup only; the error never grants transition authority.
func (o *Operation) TryAcquireLifetimeOwner(ctx context.Context) (*taskdir.LifetimeOwnerLease, error) {
	return o.control.TryAcquireLifetimeOwnerContext(ctx)
}

func (o *Operation) Receipt(ctx context.Context) (contract.Receipt, error) {
	return wrecord.ReadValue(ctx, o.control, o.reading, func(tx *taskdir.ControlTransaction) (contract.Receipt, error) {
		var result contract.Receipt
		if err := tx.Read("receipt.json", &result); err != nil {
			return result, err
		}
		if result.SchemaVersion != task.SchemaVersion || result.RequestSHA256 != o.digest || result.NumericTaskID < 0 {
			return result, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return result, tx.Verify("receipt.json", result)
	})
}

func (o *Operation) RecordResult(ctx context.Context, result contract.OperationResult) error {
	if err := wrecord.RequireActing(o.reading); err != nil {
		return err
	}
	if err := resultpolicy.Validate(result, o.request.Kind, o.request.OperationID, o.digest); err != nil {
		return err
	}
	_, err := o.control.PutContext(ctx, "result.json", result)
	return err
}

func (o *Operation) Result(ctx context.Context) (contract.OperationResult, error) {
	// An absent result is reported only after the transaction succeeded.
	type resultRead struct {
		result contract.OperationResult
		absent error
	}
	// A result that failed validation is no result: callers must never see
	// or project the rejected candidate.
	read, err := wrecord.ReadValue(ctx, o.control, o.reading, func(tx *taskdir.ControlTransaction) (resultRead, error) {
		var result contract.OperationResult
		if err := tx.Read("result.json", &result); err != nil {
			if task.RecordAbsent(err) {
				return resultRead{absent: err}, nil
			}
			return resultRead{}, wrecord.ClassifyRead(err)
		}
		if err := resultpolicy.Validate(result, o.request.Kind, o.request.OperationID, o.digest); err != nil {
			return resultRead{}, wrecord.Refuse(tx, err)
		}
		return resultRead{result: result}, tx.Verify("result.json", result)
	})
	if err != nil {
		return contract.OperationResult{}, err
	}
	return read.result, read.absent
}

// ScratchPath remains outside the provider checkout and inside owned state.
func ScratchPath(root, operationID string) string {
	return workspacepath.WorkspaceArtifactDirectory(root, operationID)
}
