package guardian

import (
	"context"
	"errors"
	"fmt"

	guardiancontainment "github.com/hishamkaram/delegation-layer/internal/guardian/containment"
	guardianregistration "github.com/hishamkaram/delegation-layer/internal/guardian/internal/registration"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func (g *Guardian) prepareRunScope(ctx context.Context) (string, guardiansetup.Scope, error) {
	bootID, err := g.options.BootID()
	if err != nil {
		return "", nil, fmt.Errorf("read lifetime boot identity: %w", err)
	}
	if bootID == "" {
		return "", nil, fmt.Errorf("%w: empty lifetime boot identity", guardiansetup.ErrInvalid)
	}
	plan, err := g.options.PlanFactory(g.options.RootID, g.options.OwnerKind, g.options.TaskID)
	if err != nil {
		return "", nil, fmt.Errorf("plan lifetime scope: %w", err)
	}
	if err = g.recordIntent(ctx, plan, bootID); err != nil {
		return "", nil, err
	}
	if g.placement, err = g.resolvePlacement(ctx); err != nil {
		return "", nil, err
	}
	scope, err := g.options.ScopeFactory(plan)
	if errors.Is(err, scopeerr.ErrScopeExists) {
		recoveryCtx, cancel := guardianrecovery.OwnedContext(ctx)
		recoveryErr := g.options.ReconcileOwned(recoveryCtx)
		cancel()
		if recoveryErr != nil {
			return "", nil, fmt.Errorf("reconcile existing lifetime scope: %w", recoveryErr)
		}
		if terminalErr := g.replay().BeforeLaunch(ctx); terminalErr != nil {
			return "", nil, terminalErr
		}
		scope, err = g.options.ScopeFactory(plan)
	}
	if err != nil {
		return "", nil, fmt.Errorf("create lifetime scope: %w", err)
	}
	if scope == nil {
		return "", nil, fmt.Errorf("%w: scope factory returned nil scope", guardiansetup.ErrInvalid)
	}
	return bootID, scope, nil
}

// resolvePlacement fixes the custody placement this run registers. A committed
// registration is the only placement authority once it exists, including its
// nil placement. A confirmed clean absence leaves new registrations unplaced.
func (g *Guardian) resolvePlacement(ctx context.Context) (*lifetimeplacement.LifetimeCustodyPlacement, error) {
	registration, err := g.options.Records.ReadLifetimeRegistrationContext(ctx)
	if err == nil {
		if registration == nil {
			return nil, fmt.Errorf("%w: registration reader returned nil record", task.ErrEvidenceFault)
		}
		return registration.CustodyPlacement.Clone(), nil
	}
	if !task.RecordAbsent(err) {
		return nil, fmt.Errorf("read lifetime registration before custody placement: %w", err)
	}
	return nil, nil
}

func (g *Guardian) bindAndRecordRunScope(ctx context.Context, bootID string) error {
	if err := g.scope.BindOwnerProcess(); err != nil {
		cleanupCtx, cancel := guardianrecovery.OwnedContext(ctx)
		cleanupErr := g.resolveCreatedScopeFailure(cleanupCtx, bootID)
		cancel()
		return errors.Join(fmt.Errorf("bind lifetime scope owner: %w", err), cleanupErr)
	}
	if err := g.recordRegistration(ctx, bootID); err != nil {
		cleanupCtx, cancel := guardianrecovery.OwnedContext(ctx)
		cleanupErr := g.resolveCreatedScopeFailure(cleanupCtx, bootID)
		cancel()
		return errors.Join(err, cleanupErr)
	}
	return nil
}

// resolveCreatedScopeFailure is the sole setup-failure resolver. Its caller
// retains the lifetime-owner lease. A scope is destroyed without a terminal
// record only after a fresh registration read proves that this exact scope was
// never published.
func (g *Guardian) resolveCreatedScopeFailure(ctx context.Context, bootID string) error {
	registration, err := g.options.Records.ReadLifetimeRegistrationContext(ctx)
	if task.RecordAbsent(err) {
		return g.disposeUnregisteredScope(ctx)
	}
	if err != nil {
		return fmt.Errorf("read lifetime registration after write failure: %w", err)
	}
	if !g.registrationNamesScope(registration, bootID) {
		disposeErr := g.disposeUnregisteredScope(ctx)
		return prooferr.Classify(taskfault.ErrIdentityMismatch, disposeErr)
	}
	if !guardianregistration.SamePlacement(registration.CustodyPlacement, g.placement) {
		// The registration publishes this exact native scope, so the scope is
		// registered and must stay resident. Its foreign placement is neither
		// adopted nor acknowledged; finalization keeps retrying this resolver.
		return fmt.Errorf("%w: lifetime registration custody placement differs from this run", task.ErrEvidenceFault)
	}
	if err = g.recordRegistration(ctx, bootID); err != nil {
		return fmt.Errorf("acknowledge lifetime registration after setup failure: %w", err)
	}
	return g.terminateAndRecord(ctx, lifetimerecord.LifetimeTerminationRecovery)
}

func (g *Guardian) disposeUnregisteredScope(ctx context.Context) error {
	err := guardiancontainment.DisposeUnregistered(ctx, g.scope, g.scope.Reference().Assurance())
	if err == nil {
		g.unregisteredDisposed = true
		g.scopeDestroyed = true
	}
	return err
}

// registrationMatchesScope requires both this native scope and this run's
// custody placement.
func (g *Guardian) registrationMatchesScope(registration *lifetimerecord.LifetimeRegistrationRecord, bootID string) bool {
	return g.registrationNamesScope(registration, bootID) &&
		guardianregistration.SamePlacement(registration.CustodyPlacement, g.placement)
}

// registrationNamesScope compares only the native scope identity. Failure
// resolution uses it to decide whether this scope was ever published.
func (g *Guardian) registrationNamesScope(registration *lifetimerecord.LifetimeRegistrationRecord, bootID string) bool {
	if registration == nil || g.scope == nil {
		return false
	}
	ref := g.scope.Reference()
	return guardianregistration.NamesScope(registration, ref, bootID, guardianregistration.Run{RootID: g.options.RootID, TaskID: g.options.TaskID, OwnerKind: g.options.OwnerKind, Unlimited: g.options.Unlimited, Deadline: g.options.Deadline})
}

func (g *Guardian) recordIntent(ctx context.Context, plan lifetimeplan.Plan, bootID string) error {
	record, err := g.options.Records.RecordLifetimeIntentContext(ctx, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: string(plan.Kind()),
		Assurance: string(plan.Assurance()),
		ScopePlan: plan.Identifier(),
		BootID:    bootID,
		Deadline:  g.options.Deadline,
	})
	if err != nil {
		return fmt.Errorf("record lifetime intent: %w", err)
	}
	if record == nil || record.TaskID != g.options.TaskID || record.ScopePlan != plan.Identifier() {
		return fmt.Errorf("%w: intent writer returned invalid record", guardiansetup.ErrInvalid)
	}
	return nil
}

func (g *Guardian) recordRegistration(ctx context.Context, bootID string) error {
	ref := g.scope.Reference()
	record, err := g.options.Records.RecordLifetimeRegistrationContext(ctx, lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: string(ref.Kind()),
		Assurance: string(ref.Assurance()),
		ScopeID:   ref.Identifier(),
		BootID:    bootID,
		Deadline:  g.options.Deadline,

		CustodyPlacement: g.placement.Clone(),
	})
	if err != nil {
		return fmt.Errorf("record lifetime registration: %w", err)
	}
	if !g.registrationMatchesScope(record, bootID) {
		return fmt.Errorf("%w: registration writer returned invalid record", guardiansetup.ErrInvalid)
	}
	g.registrationRecorded = true
	return nil
}
