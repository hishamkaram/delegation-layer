package infrastructure

import (
	"context"
	"runtime/debug"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/launchselection"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Operation exposes immutable, verified startup records. Only the fixed entry
// constructs it; its artifacts are derived from the intent, never a second head.
// Construction validates the birth context; the request handler separately
// resolves the context selected for each preparation. It is data, not Start permission.
type Operation struct {
	intent infrastartup.StartupIntent
}

func newRootOwnerOperation(intent infrastartup.StartupIntent, launchContext infralaunch.LaunchContext) (Operation, error) {
	if err := launchselection.ValidateEntry(intent, launchContext); err != nil {
		return Operation{}, err
	}
	return Operation{intent: intent}, nil
}

func (o Operation) Intent() infrastartup.StartupIntent { return o.intent }

func (o Operation) Artifacts() infrastartup.Artifacts { return o.intent.Inputs.Artifacts }

func (o Operation) defaultContextReference() infralaunch.LaunchContextReference {
	return o.intent.Inputs.Context
}

func (o Operation) Validate() error { return o.intent.Validate() }

// PrivateGenerationGuard guards only the exact canonical binding/generation
// commit callback. The control owner retains bootstrap before invoking it.
// It is structural to avoid a Pueue implementation dependency in this package.
type PrivateGenerationGuard interface {
	GuardPrivateGenerationCommit(context.Context, string, func() error) error
}

// ResidentGuards is borrowed from the sole successfully published entry owner.
// Both mutation edges validate the same held instance, root and publication.
type ResidentGuards interface {
	infraobservation.DaemonStartGuard
	PrivateGenerationGuard
}

// DaemonWaitOwner retains the canonical daemon completion handle for resident
// shutdown. Pueue retains the sole Wait; PID alone is no mutation authority.
type DaemonWaitOwner interface {
	RegisterDaemonWait(root string, pid int, done <-chan struct{}) error
}

// EntryHost is implemented by trusted app composition, never caller-supplied
// dependencies. The child owns native birth checks; the parent owns managed
// build eligibility, custody policy and canonical supervisor preparation.
// Failed resource cleanup must retain actual owners in an error node implementing
// ResidentCleanupCompletion. The server stops admission and retains every such
// fault through disposal; neither that marker nor a reply certifies closure.
// A preflight birth opens only metadata. Any later independently authorized
// preparation, including fresh v4 work, must establish normal filesystem support
// before its effects; the passive birth supplies no such assurance.
type EntryHost interface {
	ValidateRunner(context.Context, string, string, *debug.BuildInfo) error
	ValidateEstablishment(context.Context, *taskdir.Store, infrastartup.InitialOperation) error
	ObserveRuntimeRestartCustody(context.Context, Operation, infralaunch.LaunchContext, DaemonWaitOwner) (infrarestart.RuntimeRestartCustody, error)
	EnsureOwnRoot(context.Context, Operation, infralaunch.LaunchContext, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error)
	RecoverSaved(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error)
	PrepareContinuation(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error)
	MigrateOwnRoot(context.Context, Operation, infralaunch.LaunchContext, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error)
	PrepareRuntimeRestart(context.Context, Operation, infralaunch.LaunchContext, infrastartup.StartupReference, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error)
	ClassifyPreparation(error) infrapreparation.PreparationFailure
}

// The immutable startup intent owns artifact and context selection. Assumption
// and publication independently revalidate the actual instance lease and root.
func readEntryOperation(ctx context.Context, store *taskdir.ReadOnlyStore, intent infrastartup.StartupIntent) (Operation, error) {
	if err := intent.Validate(); err != nil {
		return Operation{}, err
	}
	selected, err := contextread.Passive(ctx, store, intent.Inputs.Context)
	if err != nil {
		return Operation{}, err
	}
	return newRootOwnerOperation(intent, selected)
}
