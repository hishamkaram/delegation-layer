package guardian

import (
	"context"
	"errors"
	"fmt"
	"sync"

	guardianreader "github.com/hishamkaram/delegation-layer/internal/guardian/internal/reader"
	guardianreplay "github.com/hishamkaram/delegation-layer/internal/guardian/internal/replay"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

// Guardian owns one managed worker, its native scope handle, and the lifetime
// lease through durable finalization. Its mutable transition state is private.
type Guardian struct {
	options guardiansetup.Options

	runMu   sync.Mutex
	running bool

	owner  guardiansetup.Owner
	scope  guardiansetup.Scope
	codec  *guardianwire.Codec
	bootID string
	// placement is resolved once before scope creation and never mutated.
	placement *lifetimeplacement.LifetimeCustodyPlacement

	registrationRecorded   bool
	unregisteredDisposed   bool
	terminationRecorded    bool
	terminationEmptyProven bool
	terminationCause       string
	helloReceived          bool
	fenced                 bool
	terminal               bool
	workerStarted          bool
	workerPID              int
	workerRef              *processidentity.ProcessRef
	workerAborted          bool
	workerSHA256           string
	workerWait             <-chan error
	workerWaitObserved     bool
	workerWaitErr          error
	workerWaitFacts        *lifetimefacts.LifetimeWorkerWaitFacts
	workerWaitRecorded     bool
	workerWaitConflict     error
	pendingStartFenced     bool
	scopeDestroyed         bool
	scopeReleased          bool
	ownerReleased          bool
	authorizedSequence     uint64
	activeSequence         uint64
	nextSequence           uint64
	launchRefs             []launchidentity.LaunchRef
}

// Run acquires the task lifetime owner, registers the strongest available
// scope, starts one worker, and then serves the private lifetime protocol.
func (g *Guardian) Run(ctx context.Context) (resultErr error) {
	if g == nil || ctx == nil {
		return guardiansetup.ErrInvalid
	}
	if !g.beginRun() {
		return fmt.Errorf("%w: guardian already running", guardiansetup.ErrInvalid)
	}
	defer g.endRun()
	return g.runOwned(ctx)
}

// runOwned holds the lifetime-owner lease across scope creation, worker
// execution, and finalization. Native termination becomes durable before the
// guardian waits for the worker, because that worker may itself be waiting for
// a provider process owned by the scope. The exception is a started worker
// whose identity was never recorded: it was never acknowledged and launched
// nothing, so its Wait becomes durable before the empty-scope termination.
func (g *Guardian) runOwned(ctx context.Context) (resultErr error) {
	startupCtx, cancelStartup := g.startupContext(ctx)
	defer cancelStartup()
	preparationCtx := ctx
	if g.options.Unlimited {
		preparationCtx = startupCtx
	}
	_, err := g.acquireRunOwner(preparationCtx)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, g.finalizeOwnedRun(ctx)) }()
	if err = g.replay().BeforeLaunch(preparationCtx); err != nil {
		return err
	}
	if g.deadlineReached() {
		return g.replay().RecoverExpired(ctx, errLifetimeGuardianDeadline)
	}

	// Startup persistence runs under the immutable business deadline, so a
	// caller without a deadline never falls back to the store's short default.
	// Owner, replay, worker, serve and finalization keep the caller's context.
	bootID, scope, err := g.prepareRunScope(startupCtx)
	if err != nil {
		return err
	}
	g.scope = scope
	g.bootID = bootID
	if err = g.bindAndRecordRunScope(startupCtx, bootID); err != nil {
		return err
	}
	if g.startupExpired() {
		return g.recoverWithCause(ctx, errLifetimeGuardianStartupDeadline)
	}
	if g.deadlineReached() {
		return g.recoverWithCauseAndKind(ctx, errLifetimeGuardianDeadline, lifetimerecord.LifetimeTerminationBudget)
	}
	codec, err := guardianwire.New(g.options.Connection)
	if err != nil {
		cause := fmt.Errorf("create lifetime control codec: %w", err)
		return errors.Join(cause, g.recoverWithCause(ctx, cause))
	}
	g.codec = codec
	receiveCtx, cancelReceive := g.receiveContext(ctx)
	defer cancelReceive()
	reader := guardianreader.Start(codec, receiveCtx)

	waitDone, err := g.startAndRecordWorker(preparationCtx, reader, bootID)
	if err != nil {
		return err
	}

	serveResult := g.serve(ctx, reader, waitDone)
	readerErr := g.stopReader(ctx, reader)
	return errors.Join(serveResult.err, readerErr)
}

func (g *Guardian) acquireRunOwner(ctx context.Context) (guardiansetup.Owner, error) {
	owner, err := g.options.AcquireOwner(ctx)
	if owner != nil {
		g.owner = owner
	}
	if err != nil {
		return owner, fmt.Errorf("acquire lifetime owner: %w", releaseOwnerWithError(owner, err))
	}
	if owner == nil {
		return nil, fmt.Errorf("%w: owner acquisition returned nil lease", guardiansetup.ErrInvalid)
	}
	g.owner = owner
	return owner, nil
}

func (g *Guardian) beginRun() bool {
	g.runMu.Lock()
	defer g.runMu.Unlock()
	if g.running {
		return false
	}
	g.running = true
	return true
}

func (g *Guardian) endRun() {
	g.runMu.Lock()
	g.running = false
	g.runMu.Unlock()
}

// Concrete native owners retain their cleanup handle in an error. Other Owner
// implementations remain owned by Guardian and use the original Release port.
func releaseOwnerWithError(owner guardiansetup.Owner, cause error) error {
	if owner == nil {
		return cause
	}
	retaining, ok := owner.(retainingOwner)
	if ok {
		return retaining.ReleaseWithError(cause)
	}
	return errors.Join(cause, owner.Release())
}

type retainingOwner interface {
	ReleaseWithError(error) error
}

// New constructs the canonical lifecycle owner. Runtime state stays private
// to the guardian after validating its options.
func New(options guardiansetup.Options) (*Guardian, error) {
	resolved, err := guardiansetup.Resolve(options)
	if err != nil {
		return nil, err
	}
	return &Guardian{options: resolved}, nil
}

// replay passes only the durable record reader and the already-owned
// reconciliation action. It never transfers the live guardian lease.
func (g *Guardian) replay() guardianreplay.Gate {
	return guardianreplay.Gate{Records: g.options.Records, OwnerKind: g.options.OwnerKind, ReconcileOwned: g.options.ReconcileOwned}
}
