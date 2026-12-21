// Package supervisor matches private workspace queue rows to their operation journals.
package supervisor

import (
	"context"
	"errors"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	journalread "github.com/hishamkaram/delegation-layer/internal/workspaces/internal/journal"
)

// InspectPrivateOperation is the application's auxiliary-owner
// dispatch. The queue transports one label/receipt; the canonical journal
// family alone decides closure and whether that exact row can be removed.
func InspectPrivateOperation(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, id string, job queuestatus.Job, reading taskdir.ControlReading) (found bool, resultErr error) {
	operation, err := journalread.For(reading).Operation(ctx, store, id)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if err := rejectInspectionOperationCollision(ctx, store, id, reading); err != nil {
		return true, err
	}
	if err := validatePrivateWorkspaceIdentity(ctx, store, group, id, job, operation, reading); err != nil {
		return true, err
	}
	if reading != taskdir.ProveControlReads {
		// A report describes the closure and commits nothing on it.
		_, err := wsclosure.ReportOperationProof(ctx, operation)
		return true, err
	}
	return true, ReconcileEndedWorkspaceOperation(ctx, operation, job)
}

// rejectInspectionOperationCollision reads a same-ID inspection journal under
// the caller's reading: a report finds the collision without proving it.
func rejectInspectionOperationCollision(ctx context.Context, store *taskdir.Store, id string, reading taskdir.ControlReading) error {
	load := inspectionop.LoadOperationReportContext
	if reading == taskdir.ProveControlReads {
		load = inspectionop.LoadOperationContext
	}
	other, err := load(ctx, store, id)
	if err == nil {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, other.Close())
	}
	if !task.RecordAbsent(err) {
		return err
	}
	return nil
}

func validatePrivateWorkspaceIdentity(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, id string, job queuestatus.Job, operation *workspaceoperation.Operation, reading taskdir.ControlReading) error {
	request := operation.Request()
	receipt, err := operation.Receipt(ctx)
	if err != nil {
		return err
	}
	matches, err := scanread.FromControl(reading).MigrationMatches(store.Root, group.Supervisor, request.Supervisor)
	if err != nil {
		return err
	}
	identity := queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: id, QueueGroup: "default"}
	if !matches || receipt.NumericTaskID != job.ID || job.Label == nil || *job.Label != identity.Label() || job.Group != identity.Group() {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func ReconcileEndedWorkspaceOperation(ctx context.Context, operation *workspaceoperation.Operation, _ queuestatus.Job) error {
	_, err := wsclosure.ReadOperationProof(ctx, operation)
	return err
}

// RecoverPrivateOperation enters the existing workspace closure owner without
// inventing a queue row or granting removal, result or reuse authority.
func RecoverPrivateOperation(ctx context.Context, store *taskdir.Store, id string) (resultErr error) {
	operation, err := workspaceoperation.LoadOperation(ctx, store, id)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	_, err = wsclosure.OperationClosed(ctx, operation)
	return err
}
