package replay

import (
	"context"
	"errors"
	"fmt"

	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

type Records interface {
	ReadLifetimeIntentContext(context.Context) (*lifetimerecord.LifetimeIntentRecord, error)
	ReadLifetimeRegistrationContext(context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error)
	LoadDurableLifetimeEvidenceContext(context.Context, lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error)
}

type Gate struct {
	Records        Records
	OwnerKind      string
	ReconcileOwned func(context.Context) error
}

type lifetimeTaskLaunchRefusalReader interface {
	TaskLaunchRefusedContext(context.Context) (bool, error)
}

// lifetimeUnlaunchedReader is optional so existing task and inspection test
// records retain their narrow lifetime contract. Workspace guardians must
// provide it because their launch fence is an additional terminal refusal.
type lifetimeUnlaunchedReader interface {
	ReadLifetimeUnlaunchedContext(context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error)
}

// RecoverExpired refuses fresh work after its immutable deadline while
// preserving recovery authority for durable state left by an earlier owner.
func (g Gate) RecoverExpired(ctx context.Context, deadlineErr error) error {
	intent, err := guardianrecovery.OptionalIntent(g.Records.ReadLifetimeIntentContext(ctx))
	if err != nil {
		return errors.Join(deadlineErr, err)
	}
	registration, err := guardianrecovery.OptionalRegistration(g.Records.ReadLifetimeRegistrationContext(ctx))
	if err != nil {
		return errors.Join(deadlineErr, err)
	}
	if intent == nil && registration == nil {
		return deadlineErr
	}
	recoveryCtx, cancel := guardianrecovery.OwnedContext(ctx)
	defer cancel()
	return errors.Join(deadlineErr, g.ReconcileOwned(recoveryCtx))
}

func (g Gate) BeforeLaunch(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	// An earlier owner can stop after linking a record and before its
	// directory barrier, and owner acquisition does not repeat that barrier
	// under the lease. Replay therefore decides only on records the store
	// proved durable as it read them.
	durable, err := g.Records.LoadDurableLifetimeEvidenceContext(ctx, lifetimeread.AcceptLifetimeEvidence)
	if err != nil {
		return fmt.Errorf("read lifetime evidence before launch: %w", err)
	}
	evidence, err := durable.Require()
	if err != nil {
		return err
	}
	refused, err := g.taskLaunchRefused(ctx)
	if err != nil {
		return err
	}
	if decided, decidedErr := g.refuseDecidedWorkerReplay(ctx, evidence); decided {
		return decidedErr
	}
	return g.refuseTerminatedReplay(ctx, evidence, refused)
}

// refuseDecidedWorkerReplay refuses a replay whose single worker is already
// decided: by a completion disposition, an auxiliary unlaunched fence or a
// recorded worker. It reports false when no such evidence exists; every
// refusal it reports carries a non-nil error.
func (g Gate) refuseDecidedWorkerReplay(ctx context.Context, evidence lifetimeclosure.LifetimeEvidence) (bool, error) {
	if err := g.refuseAuxiliaryUnlaunchedReplay(ctx); err != nil {
		return true, err
	}
	// Any durable completion disposition decides this lifetime's single worker:
	// an absence witness, or the Wait of a worker that already started. A
	// second worker's Wait could never be recorded over that create-once winner.
	if lifetimerecord.LifetimeWorkerWaitProvesAbsence(evidence.WorkerWait) {
		return true, g.terminalReplayError(ctx, evidence)
	}
	// A recorded worker also decides the single worker before its Wait is
	// recorded: an earlier owner started it, so a replay never starts another.
	if evidence.WorkerWait != nil || evidence.Worker != nil {
		return true, g.reconcileDecidedLifetime(ctx, evidence)
	}
	return false, nil
}

// refuseTerminatedReplay refuses a replay over a durable termination, or over
// a durably refused task launch. Without either the replay may proceed.
func (g Gate) refuseTerminatedReplay(ctx context.Context, evidence lifetimeclosure.LifetimeEvidence, refused bool) error {
	if evidence.Termination == nil {
		if refused {
			return g.refusedLaunchReplayError(ctx, evidence)
		}
		return nil
	}
	if !evidence.Termination.ScopeEmpty {
		return fmt.Errorf("%w: termination reader returned invalid record", task.ErrEvidenceFault)
	}
	return g.terminalReplayError(ctx, evidence)
}

// terminalReplayError refuses a replay over durable lifetime evidence. Only a
// closure the canonical resolver accepts as closed is terminal; an open one,
// such as a termination whose Wait the previous owner never recorded, is
// reconciled under this owner lease first. Contradictory records, such as an
// unbound cooperative Wait beside a durable launch, are reported as the
// evidence fault they are, never masked as a terminal task (#257).
func (g Gate) terminalReplayError(ctx context.Context, evidence lifetimeclosure.LifetimeEvidence) error {
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return fmt.Errorf("resolve terminal lifetime before replay: %w", err)
	}
	if !closure.Closed() {
		return g.reconcileUnfinishedLifetime(ctx)
	}
	return task.ErrTerminalTask
}

// taskLaunchRefused reports whether a task's launch was durably refused.
// Other owner kinds have no task launch refusal.
func (g Gate) taskLaunchRefused(ctx context.Context) (bool, error) {
	if g.OwnerKind != lifetimerecord.LifetimeOwnerTask {
		return false, nil
	}
	reader, ok := g.Records.(lifetimeTaskLaunchRefusalReader)
	if !ok {
		return false, fmt.Errorf("%w: task lifetime records do not expose launch refusal", guardiansetup.ErrInvalid)
	}
	return reader.TaskLaunchRefusedContext(ctx)
}

// refusedLaunchReplayError refuses a replay whose task launch was durably
// refused. A lifetime an earlier owner already prepared is resolved first, so
// the refusal never hides an open lifetime or a contradiction in its records.
func (g Gate) refusedLaunchReplayError(ctx context.Context, evidence lifetimeclosure.LifetimeEvidence) error {
	if evidence.Intent == nil && evidence.Registration == nil {
		return task.ErrTerminalTask
	}
	return g.terminalReplayError(ctx, evidence)
}

// reconcileDecidedLifetime refuses a replay whose worker is already decided.
// An earlier owner can stop after recording a started worker's Wait and before
// its empty-scope termination, so the unfinished lifetime is first reconciled
// under this owner lease: the same owned recovery a scope collision runs.
func (g Gate) reconcileDecidedLifetime(ctx context.Context, evidence lifetimeclosure.LifetimeEvidence) error {
	if evidence.Termination == nil {
		// Owned recovery resolves these records itself and reports a
		// contradiction among them as its own failure.
		return g.reconcileUnfinishedLifetime(ctx)
	}
	if !evidence.Termination.ScopeEmpty {
		return fmt.Errorf("%w: termination reader returned invalid record", task.ErrEvidenceFault)
	}
	return g.terminalReplayError(ctx, evidence)
}

// reconcileUnfinishedLifetime runs owned recovery over a lifetime whose
// durable evidence is not yet a closed closure, then refuses the replay: the
// lifetime's single worker or scope was already decided. A failed recovery is
// reported as itself, not as a terminal task, because the lifetime is still
// open; the replay is refused either way.
func (g Gate) reconcileUnfinishedLifetime(ctx context.Context) error {
	recoveryCtx, cancel := guardianrecovery.OwnedContext(ctx)
	defer cancel()
	if err := g.ReconcileOwned(recoveryCtx); err != nil {
		return fmt.Errorf("reconcile unfinished lifetime: %w", err)
	}
	return task.ErrTerminalTask
}

func (g Gate) refuseAuxiliaryUnlaunchedReplay(ctx context.Context) error {
	if g.OwnerKind != lifetimerecord.LifetimeOwnerWorkspace && g.OwnerKind != lifetimerecord.LifetimeOwnerInspection {
		return nil
	}
	reader, ok := g.Records.(lifetimeUnlaunchedReader)
	if !ok {
		return fmt.Errorf("%w: auxiliary lifetime records do not expose the unlaunched reader", guardiansetup.ErrInvalid)
	}
	unlaunched, err := reader.ReadLifetimeUnlaunchedContext(ctx)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read lifetime unlaunched fence before launch: %w", err)
	}
	if unlaunched == nil {
		return fmt.Errorf("%w: unlaunched reader returned nil record", task.ErrEvidenceFault)
	}
	return lifetimerecord.ErrLifetimeUnlaunched
}
