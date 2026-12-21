package submission

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
)

type workspaceBeforeSubmit func(context.Context, *workspaceoperation.Operation) error

type workspaceControlDeadlineKey struct{}

// The coordinator owns the complete scheduling transaction. A short observer
// cannot interrupt its receipt-before-enqueue commit; neither observation nor
// replay extends the helper's original deadline or this control cutoff.
func ScheduleOperation(observer context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps OperationOptions, spec OperationSpec, beforeSubmit workspaceBeforeSubmit) (*workspaceoperation.Operation, error) {
	control, cancel := Control(observer, deps)
	defer cancel()
	deadline, err := workspaceOperationDeadline(spec)
	if err != nil {
		return nil, err
	}
	operation, err := resolveWorkspaceSchedulingPurpose(control, store, resource, spec)
	if err != nil {
		return nil, err
	}
	if operation != nil {
		return operation, scheduleResolvedWorkspaceOperation(control, store, resource, operation, deps, spec, beforeSubmit)
	}
	spec.Deadline = deadline
	parsed, err := time.Parse(time.RFC3339Nano, deadline)
	if err != nil {
		return nil, err
	}
	// Expired, never-created purposes still need their immutable request and
	// no-launch fence. This control-only path never obtains a submission permit.
	if !time.Now().Before(parsed) {
		operation, err = ensureWorkspaceOperation(control, store, resource, deps, spec)
		if err != nil {
			return operation, err
		}
		_, err = wsclosure.OperationClosed(control, operation)
		return operation, err
	}
	scheduling, finish := context.WithDeadline(control, parsed)
	defer finish()
	operation, err = ensureWorkspaceOperation(scheduling, store, resource, deps, spec)
	if err != nil {
		return operation, err
	}
	return operation, submitWorkspaceOperationAfter(scheduling, store, operation, deps, beforeSubmit)
}

func Control(observer context.Context, deps OperationOptions) (context.Context, context.CancelFunc) {
	// Only this owner stores the immutable cutoff. Nested scheduling/finalization
	// keeps its parent's cancellation and deadline instead of detaching again.
	if cutoff, ok := observer.Value(workspaceControlDeadlineKey{}).(time.Time); ok {
		return context.WithDeadline(observer, cutoff)
	}
	cutoff := time.Now().Add(pueue.PrivateControlTimeout(pueue.Options{ObservationTimeout: deps.ObservationTimeout}))
	control, cancel := context.WithDeadline(context.WithoutCancel(observer), cutoff)
	return context.WithValue(control, workspaceControlDeadlineKey{}, cutoff), cancel
}

func resolveWorkspaceSchedulingPurpose(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, spec OperationSpec) (*workspaceoperation.Operation, error) {
	reference, err := resource.AssociatedOperation(ctx, spec.Purpose)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return readWorkspacePurpose(ctx, store, resource, reference, spec)
}

func scheduleResolvedWorkspaceOperation(control context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operation *workspaceoperation.Operation, deps OperationOptions, spec OperationSpec, beforeSubmit workspaceBeforeSubmit) error {
	if !time.Now().Before(operation.Deadline()) {
		if err := bindWorkspacePurpose(control, resource, operation.Request(), spec); err != nil {
			return err
		}
		_, err := wsclosure.OperationClosed(control, operation)
		return err
	}
	scheduling, cancel := context.WithDeadline(control, operation.Deadline())
	defer cancel()
	if err := bindWorkspacePurpose(scheduling, resource, operation.Request(), spec); err != nil {
		return err
	}
	return submitWorkspaceOperationAfter(scheduling, store, operation, deps, beforeSubmit)
}

func submitWorkspaceOperationAfter(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation, deps OperationOptions, beforeSubmit workspaceBeforeSubmit) error {
	if beforeSubmit != nil {
		if err := beforeSubmit(ctx, operation); err != nil {
			return err
		}
	}
	return SubmitOperation(ctx, store, operation, deps)
}

// Redrive keeps the same request, submission permit, and absolute cutoff.
func ScheduleExistingOperation(observer context.Context, store *taskdir.Store, operation *workspaceoperation.Operation, deps OperationOptions) error {
	control, cancel := Control(observer, deps)
	defer cancel()
	if !time.Now().Before(operation.Deadline()) {
		_, err := wsclosure.OperationClosed(control, operation)
		return err
	}
	scheduling, finish := context.WithDeadline(control, operation.Deadline())
	defer finish()
	return SubmitOperation(scheduling, store, operation, deps)
}

func CloseOperation(operation *workspaceoperation.Operation) error {
	if operation == nil {
		return nil
	}
	return operation.Close()
}
