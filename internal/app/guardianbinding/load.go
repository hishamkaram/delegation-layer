package guardianbinding

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionlifetime"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionrecord"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"

	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

// Binding ties the lifetime owner to the same saved journal used after termination.
// Close must follow both guardian completion and any custody handoff.
type Binding struct {
	unlimited bool
	ownerKind string
	records   guardiansetup.Records
	// Closure reads the same journal family for the post-run custody release.
	// Workspace runs leave it nil because they have no custody placement.
	Closure guardianclosure.DurableClosureRecords
	// PrivateSupervisor classifies the saved validated binding. An ordinary
	// private run hands closed custody to the elected maintenance owner; a
	// private inspection's release fault persists a full maintenance wake; an
	// external one is retried by the next observer of the same records.
	PrivateSupervisor bool
	acquireOwner      func(context.Context) (guardiansetup.Owner, error)
	reconcileOwned    func(context.Context) error
	userStop          func() (bool, error)
	deadline          time.Time
	startupDeadline   time.Time
	closeOwner        func() error
}

func Load(store *taskdir.Store, parsed runnerargs.Values) (Binding, error) {
	state := Binding{ownerKind: lifetimerecord.LifetimeOwnerTask}
	if parsed.WorkspaceOperation {
		return loadWorkspace(store, parsed.TaskID)
	}
	if parsed.Inspection {
		operation, err := inspectionrecord.Load(store, parsed.TaskID)
		if err != nil {
			return Binding{}, err
		}
		state.ownerKind = lifetimerecord.LifetimeOwnerInspection
		state.records = operation
		state.Closure = operation
		state.PrivateSupervisor = supervisorroot.IsPrivateConfig(store.Root, operation.Request().Binding.Supervisor.ConfigPath)
		state.acquireOwner = func(ctx context.Context) (guardiansetup.Owner, error) {
			return operation.AcquireLifetimeOwner(ctx)
		}
		state.reconcileOwned = func(ctx context.Context) error {
			return inspectionlifetime.ReconcileInspectionLifetimeOwned(ctx, operation)
		}
		state.deadline = operation.Deadline()
		state.closeOwner = operation.Close
		return state, nil
	}

	td, err := store.OpenTask(parsed.TaskID)
	if err != nil {
		return Binding{}, err
	}
	req, meta, preparedErr := td.PreparedRecords()
	if preparedErr != nil {
		return Binding{}, errors.Join(preparedErr, td.Close())
	}
	budget, err := req.ExecutionBudget()
	if err != nil {
		return Binding{}, errors.Join(err, td.Close())
	}
	state.unlimited = budget.Unlimited()
	if state.unlimited {
		state.startupDeadline = time.Now().Add(guardiansetup.UnlimitedStartupTimeout)
	}
	state.records = td
	state.Closure = td
	state.PrivateSupervisor = supervisorroot.IsPrivateConfig(store.Root, meta.SupervisorConfig.ConfigPath)
	state.acquireOwner = func(ctx context.Context) (guardiansetup.Owner, error) {
		return td.AcquireLifetimeOwner(ctx)
	}
	state.reconcileOwned = func(ctx context.Context) error {
		return guardianrecovery.ReconcileTaskLifetimeOwned(ctx, td)
	}
	state.userStop = func() (bool, error) {
		return td.ProveUserStopRequestedContext(context.Background())
	}
	if duration, finite := budget.Finite(); finite {
		state.deadline = time.Now().Add(duration)
	}
	state.closeOwner = td.Close
	return state, nil
}

func (state Binding) Options() guardiansetup.Options {
	return guardiansetup.Options{
		OwnerKind:       state.ownerKind,
		Deadline:        state.deadline,
		Unlimited:       state.unlimited,
		StartupDeadline: state.startupDeadline,
		Records:         state.records,
		AcquireOwner:    state.acquireOwner,
		ReconcileOwned:  state.reconcileOwned,
		UserStop:        state.userStop,
	}
}

func (state Binding) Close() error { return state.closeOwner() }

func loadWorkspace(store *taskdir.Store, id string) (Binding, error) {
	ctx, cancel := context.WithTimeout(context.Background(), workspace.DefaultBudget)
	defer cancel()
	operation, err := workspaceoperation.LoadOperation(ctx, store, id)
	if err != nil {
		return Binding{}, err
	}
	return Binding{
		ownerKind: lifetimerecord.LifetimeOwnerWorkspace,
		records:   operation,
		acquireOwner: func(ownerContext context.Context) (guardiansetup.Owner, error) {
			return operation.AcquireLifetimeOwner(ownerContext)
		},
		reconcileOwned: func(ownerContext context.Context) error {
			return guardianrecovery.ReconcileRecordsOwned(ownerContext, operation)
		},
		deadline:   operation.Deadline(),
		closeOwner: operation.Close,
	}, nil
}

var (
	_ guardiansetup.Records = (*taskdir.TaskDir)(nil)
	_ guardiansetup.Records = (*inspectionop.Operation)(nil)
	_ guardiansetup.Records = (*workspaceoperation.Operation)(nil)

	_ guardianclosure.ClosureRecords = (*taskdir.TaskDir)(nil)
	_ guardianclosure.ClosureRecords = (*inspectionop.Operation)(nil)
)
