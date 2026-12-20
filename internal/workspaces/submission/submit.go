package submission

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisorsubmission "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	supervisorstaged "github.com/hishamkaram/delegation-layer/internal/supervisor/staged"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/submissionclaim"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
)

func SubmitOperation(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation, deps OperationOptions) (resultErr error) {
	defer func() {
		resultErr = ControlError(resultErr)
	}()
	request := operation.Request()
	if err := wsbinding.ValidateStored(ctx, store, operation); err != nil {
		return err
	}
	if awaiting, err := awaitingSubmission(ctx, operation); !awaiting {
		return err
	}
	source, err := supervisorbinding.NewSavedBindingSource(request.RootID, infrabinding.SavedBindingWorkspaceRequest, request.OperationID, "", request.Supervisor)
	if err != nil {
		return err
	}
	supervisorOwner, err := supervisorclient.AcquireClient(deps.Runtime.OpenSaved(ctx, store, request.Supervisor, source))
	defer func() { resultErr = errors.Join(resultErr, supervisorOwner.CloseAfterPending(resultErr)) }()
	if err != nil {
		return err
	}
	ctx, supervisor, err := workspaceSubmissionClient(ctx, supervisorOwner.Client(), request.Kind, deps)
	if err != nil {
		return err
	}
	identity := queueprotocol.InspectionIdentity{RootID: request.RootID, TaskID: request.OperationID, QueueGroup: "default"}
	commit := func(observation queueobservation.InspectionObservation) error {
		if !time.Now().Before(operation.Deadline()) {
			return workspace.ErrPending
		}
		return LaunchPermissionError(operation.RecordReceipt(ctx, observation.Job.ID))
	}
	check := func(control context.Context) error {
		return workspaceOperationLaunchPermission(control, operation)
	}
	// A claimed guard is an earlier attempt whose gate already proved: this
	// attempt only recovers that submission.
	claimed, err := operation.SubmissionClaimed(ctx)
	if err != nil {
		return err
	}
	if claimed {
		return recoverWorkspaceSubmission(ctx, store.Root, operation, supervisor, identity, commit, check)
	}
	if err = validateWorkspaceOperationExecutable(store.Root, request.WorkerExecutable); err != nil {
		return err
	}
	launch := queueprotocol.Launch{RunnerExecutable: request.WorkerExecutable, RootPath: store.Root, Supervised: true, WorkspaceOperation: true}
	checkedCommit := func(observation queueobservation.InspectionObservation) error {
		if commitErr := commit(observation); commitErr != nil {
			return commitErr
		}
		return check(ctx)
	}
	// The guard is claimed only after the supervisor gate proves, so a gate
	// that cannot prove leaves it unclaimed and a retry repeats the proof.
	var claimErr error
	claim := func(locked context.Context) (pueue.InspectionSubmissionPermit, error) {
		permit, permitErr := operation.SubmissionPermit(locked)
		if permitErr != nil {
			claimErr = LaunchPermissionError(permitErr)
			return nil, claimErr
		}
		return permit, nil
	}
	_, err = supervisor.SubmitConcurrentInspectionStagedWithClaim(ctx, claim, identity, launch, supervisorsubmission.SubmissionGate(store.Root), checkedCommit)
	// Recover a concurrent winner only if the losing attempt also released
	// its leases cleanly.
	if submissionclaim.CleanLoss(claimErr, err) {
		return recoverWorkspaceSubmission(ctx, store.Root, operation, supervisor, identity, commit, check)
	}
	return err
}

// awaitingSubmission reports whether an operation still needs its supervisor
// submission: it is open, has no lifetime intent and is before its deadline.
// Otherwise it returns the operation's settled error, nil when nothing remains.
func awaitingSubmission(ctx context.Context, operation *workspaceoperation.Operation) (bool, error) {
	if _, err := wsclosure.OperationClosed(ctx, operation); err == nil {
		return false, nil
	} else if !errors.Is(err, workspace.ErrPending) || !wspending.PendingError(err) {
		return false, err
	}
	// The guardian publishes intent only after enqueue. A running helper does
	// not need another supervisor bind or queue reconciliation on every poll.
	if _, err := operation.ReadLifetimeIntentContext(ctx); err == nil {
		return false, nil
	} else if !task.RecordAbsent(err) {
		return false, err
	}
	if !time.Now().Before(operation.Deadline()) {
		return false, workspace.ErrPending
	}
	return true, nil
}

func recoverWorkspaceSubmission(ctx context.Context, root string, operation *workspaceoperation.Operation, supervisor *pueue.Client, identity queueprotocol.InspectionIdentity, commit pueue.InspectionObservationCommit, check func(context.Context) error) error {
	receipt, err := operation.Receipt(ctx)
	if err == nil {
		identity.NumericTaskID = &receipt.NumericTaskID
	} else if !task.RecordAbsent(err) {
		return err
	}
	observation, err := supervisor.ReconcileInspection(ctx, identity)
	if err != nil {
		return err
	}
	if !observation.Matched {
		return workspace.ErrPending
	}
	if observation.Job.State == queueprotocol.StateStashed {
		matches := func(id int64) error { return workspaceSchedulingReceiptMatches(ctx, operation, id) }
		_, err = supervisorstaged.RecoverStagedAuxiliaryObservationChecked(ctx, supervisor, root, observation, commit, matches, nil, check)
		return err
	}
	return workspaceSchedulingReceiptMatches(ctx, operation, observation.Job.ID)
}

func workspaceSchedulingReceiptMatches(ctx context.Context, operation *workspaceoperation.Operation, id int64) error {
	receipt, err := operation.Receipt(ctx)
	if err != nil {
		return err
	}
	if receipt.NumericTaskID != id {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func workspaceSubmissionClient(ctx context.Context, client *pueue.Client, kind string, deps OperationOptions) (context.Context, *pueue.Client, error) {
	if kind != workspace.OperationVerify {
		return ctx, client, nil
	}
	// Only the submitted verification job receives the caller environment.
	// Binding and cold daemon startup retain bounded control options.
	environment, err := deps.scopeEnvironment()
	if err != nil {
		return ctx, client, err
	}
	client, err = client.WithCommandEnvironment(environment)
	return ctx, client, err
}

// A committed receipt is historical evidence. Recheck current permission after
// its transaction returns, immediately before enqueue under the queue owner.
func workspaceOperationLaunchPermission(ctx context.Context, operation *workspaceoperation.Operation) error {
	if !time.Now().Before(operation.Deadline()) {
		return workspace.ErrPending
	}
	return LaunchPermissionError(operation.CheckLaunchPermission(ctx))
}

// A guardian can close its native scope between observation and the scheduling
// gate. Its launch refusal is pending until the next canonical closure read;
// it must neither fail a completed helper nor authorize another enqueue.
func LaunchPermissionError(err error) error {
	if prooferr.AllErrorCauses(err, func(cause error) bool {
		return prooferr.DecisionIs(cause, task.ErrTerminalTask) || prooferr.DecisionIs(cause, lifetimerecord.ErrLifetimeUnlaunched)
	}) {
		return workspace.ErrPending
	}
	return err
}

func ControlError(err error) error {
	if errors.Is(err, queueprotocol.ErrInFlight) || errors.Is(err, pueue.ErrSubmissionUncertain) || errors.Is(err, pueue.ErrEnqueueUncertain) {
		return errors.Join(workspace.ErrPending, err)
	}
	return err
}
