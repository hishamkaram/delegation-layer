// Package submission owns helper requests, bounded scheduling and receipt-before-enqueue submission.
package submission

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
)

type OperationSpec struct {
	Purpose   string
	Kind      string
	Subject   usecontract.Subject
	Budget    time.Duration
	Deadline  string
	Arguments []string
	Discard   bool
	// Checkpoint is the creation's complete selection, bound into its request
	// and compared on replay; absent for every other kind.
	Checkpoint *workspace.CheckpointSelection
}

func validateWorkspaceOperationSpec(request workspace.OperationRequest, spec OperationSpec) error {
	if request.Kind != spec.Kind || request.Subject != spec.Subject || request.Discard != spec.Discard || !slices.Equal(request.Arguments, spec.Arguments) ||
		!wsbinding.EqualCheckpointSelection(request.Checkpoint, spec.Checkpoint) {
		return taskfault.ErrIdentityMismatch
	}
	if spec.Deadline != "" && request.Deadline != spec.Deadline {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// OpenHelper binds the original deadline and runtime to one new operation.
// Its caller owns the returned journal and any resource or attempt association.
func OpenHelper(ctx context.Context, store *taskdir.Store, deps OperationOptions, workspaceID string, spec OperationSpec) (*workspaceoperation.Operation, error) {
	request, runtime, err := newWorkspaceOperationRequest(ctx, store, deps, workspaceID, spec)
	if err != nil {
		return nil, err
	}
	return openWorkspaceOperationWithRuntime(ctx, store, request, runtime)
}

// ensureWorkspaceOperation authorizes a finite helper only for a durable
// purpose. Recovering that purpose retains its first deadline and add guard.
func ensureWorkspaceOperation(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps OperationOptions, spec OperationSpec) (operation *workspaceoperation.Operation, resultErr error) {
	reference, err := resource.AssociatedOperation(ctx, spec.Purpose)
	if err == nil {
		return loadWorkspacePurpose(ctx, store, resource, reference, spec)
	}
	if !task.RecordAbsent(err) {
		return nil, err
	}
	return createWorkspaceOperation(ctx, store, resource, deps, spec)
}

func loadWorkspacePurpose(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reference workspace.OperationReference, spec OperationSpec) (*workspaceoperation.Operation, error) {
	operation, err := readWorkspacePurpose(ctx, store, resource, reference, spec)
	if err != nil {
		return nil, err
	}
	if err = bindWorkspacePurpose(ctx, resource, operation.Request(), spec); err != nil {
		return nil, errors.Join(err, operation.Close())
	}
	return operation, nil
}

func readWorkspacePurpose(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, reference workspace.OperationReference, spec OperationSpec) (*workspaceoperation.Operation, error) {
	if reference.Kind != spec.Kind {
		return nil, taskfault.ErrIdentityMismatch
	}
	operation, err := workspaceoperation.LoadOperation(ctx, store, reference.OperationID)
	if err != nil {
		return nil, err
	}
	if err = errors.Join(validateWorkspaceOperationSpec(operation.Request(), spec), wsbinding.ValidateActionRequest(ctx, resource, operation.Request())); err != nil {
		return nil, errors.Join(err, operation.Close())
	}
	return operation, nil
}

func bindWorkspacePurpose(ctx context.Context, resource *workspaceresource.Resource, request workspace.OperationRequest, spec OperationSpec) error {
	if err := validateWorkspaceOperationSpec(request, spec); err != nil {
		return err
	}
	if err := wsbinding.ValidateActionRequest(ctx, resource, request); err != nil {
		return err
	}
	// Verification and managed checkpoints are indexed only by the owner of
	// their accepted reservation. A failed Reserve must not leave an
	// unfinished authorized resource use.
	if request.Kind == workspace.OperationVerify || request.Kind == workspace.OperationCheckpoint {
		return nil
	}
	return resource.RecordOperation(ctx, request)
}

func createWorkspaceOperation(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps OperationOptions, spec OperationSpec) (operation *workspaceoperation.Operation, resultErr error) {
	operation, err := OpenHelper(ctx, store, deps, resource.Request().WorkspaceID, spec)
	if err != nil {
		return nil, err
	}

	request := operation.Request()
	winner, err := resource.AssociateOperation(ctx, spec.Purpose, request)
	if err != nil {
		return operation, err
	}
	if winner != request.OperationID {
		if err = operation.Close(); err != nil {
			return nil, err
		}
		operation, err = workspaceoperation.LoadOperation(ctx, store, winner)
		if err != nil {
			return nil, err
		}
	}
	if err = bindWorkspacePurpose(ctx, resource, operation.Request(), spec); err != nil {
		return operation, err
	}
	return operation, nil
}

// newWorkspaceOperationRequest binds one finite helper's deadline, published
// runtime binding, fresh identity and selected installed worker. Associating the
// request with a workspace purpose stays with its caller.
func newWorkspaceOperationRequest(ctx context.Context, store *taskdir.Store, deps OperationOptions, workspaceID string, spec OperationSpec) (workspace.OperationRequest, supervisorref.SupervisorRef, error) {
	deadline, err := workspaceOperationDeadline(spec)
	if err != nil {
		return workspace.OperationRequest{}, supervisorref.SupervisorRef{}, err
	}
	runner, logical, runtime, err := workspaceOperationRuntime(ctx, store, deps, deadline)
	if err != nil {
		return workspace.OperationRequest{}, runtime, err
	}
	if err = validateWorkspaceOperationExecutable(store.Root, runner); err != nil {
		return workspace.OperationRequest{}, runtime, err
	}
	id, err := randomid.NewTaskID()
	if err != nil {
		return workspace.OperationRequest{}, runtime, err
	}
	return workspace.OperationRequest{SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: id, WorkspaceID: workspaceID, Kind: spec.Kind, Subject: spec.Subject, Deadline: deadline, WorkerExecutable: runner, ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, Supervisor: logical, Arguments: spec.Arguments, Discard: spec.Discard, Checkpoint: wsbinding.CloneCheckpointSelection(spec.Checkpoint)}, runtime, nil
}

func workspaceOperationRuntime(ctx context.Context, store *taskdir.Store, deps OperationOptions, deadline string) (runner string, logical, runtime supervisorref.SupervisorRef, resultErr error) {
	runner, err := deps.Runtime.ManagedRunner()
	if err != nil {
		return "", logical, runtime, err
	}
	cutoff, err := time.Parse(time.RFC3339Nano, deadline)
	if err != nil {
		return "", logical, runtime, err
	}
	if !time.Now().Before(cutoff) {
		var found bool
		logical, found, err = bindingrecord.Read(store.Root)
		if err != nil || !found {
			return "", logical, runtime, prooferr.Classify(task.ErrEvidenceFault, err)
		}
		return runner, logical, runtime, ctx.Err()
	}
	runner, client, err := deps.Runtime.PrepareManaged(ctx, store, runner)
	owner, err := supervisorclient.AcquireClient(client, err)
	defer func() { resultErr = errors.Join(resultErr, owner.CloseAfterPending(resultErr)) }()
	if err != nil {
		return "", logical, runtime, err
	}
	return runner, owner.Client().Binding(), owner.Client().RuntimeBinding(), nil
}

// A fresh helper requires actual-runtime capability evidence. Expired metadata
// obtains no runtime: under SH its validated canonical generation may be read,
// but provider/daemon preparation and capability probes remain forbidden.
func openWorkspaceOperationWithRuntime(ctx context.Context, store *taskdir.Store, request workspace.OperationRequest, runtime supervisorref.SupervisorRef) (operation *workspaceoperation.Operation, resultErr error) {
	create := func(locked context.Context) error {
		var err error
		operation, err = workspaceoperation.OpenOperation(locked, store, request)
		return err
	}
	if runtime != (supervisorref.SupervisorRef{}) {
		resultErr = supervisorscheduling.WithAdmissionCreation(ctx, store.Root, request.Supervisor, runtime, create)
	} else {
		resultErr = withExpiredWorkspaceCreation(ctx, store, request, create)
	}
	if resultErr != nil && operation != nil {
		return nil, errors.Join(resultErr, operation.Close())
	}
	return operation, resultErr
}

func withExpiredWorkspaceCreation(ctx context.Context, store *taskdir.Store, request workspace.OperationRequest, create func(context.Context) error) error {
	cutoff, err := time.Parse(time.RFC3339Nano, request.Deadline)
	if err != nil || time.Now().Before(cutoff) {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	if !supervisorroot.IsPrivateConfig(store.Root, request.Supervisor.ConfigPath) {
		return create(ctx)
	}
	return pueue.WithSupervisorLeaseContext(ctx, store.Root, func(locked context.Context) error {
		complete, readErr := generationhistory.Complete(store.Root, request.Supervisor)
		if readErr != nil {
			return readErr
		}
		if !complete {
			return pueue.ErrPrivateSupervisorSubmissionIncomplete
		}
		// The journal written next rests on these generation records, whose
		// writer may have stopped before its barrier: prove them first.
		if proofErr := pueue.AcknowledgePrivateSubmissionAuthority(store.Root); proofErr != nil {
			return proofErr
		}
		return create(locked)
	})
}

func workspaceOperationDeadline(spec OperationSpec) (string, error) {
	if spec.Budget <= 0 {
		return "", taskfault.ErrIdentityMismatch
	}
	if spec.Deadline == "" {
		return time.Now().Add(spec.Budget).UTC().Format(time.RFC3339Nano), nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, spec.Deadline)
	if err != nil || parsed.IsZero() || parsed.UTC().Format(time.RFC3339Nano) != spec.Deadline {
		return "", taskfault.ErrIdentityMismatch
	}
	return spec.Deadline, nil
}
