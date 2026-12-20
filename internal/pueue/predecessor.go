package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/birthfuture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/upgradebirth"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/endpointprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/reselection"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restorearchive"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/upgradepair"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Only drain advancement may mint cold recovery authority. Later selection and
// migration preparation keep preparePrivateUpgradePredecessor observational.
func preparePrivateUpgradeDrainPredecessor(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, options Options) (_ *Client, current drainrecord.Record, resultErr error) {
	current = drain
	if drain.PredecessorStart.Accepted() && drain.PredecessorStart.PID == 0 {
		return nil, current, upgradestate.Pending("predecessor_birth_unknown", protocol.ErrUnknown)
	}
	client, err := bindRecordedPredecessorTransport(ctx, root.Root(), drain.Predecessor, options)
	if err != nil {
		return nil, current, err
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, client.CloseAfterPending(resultErr))
		}
	}()
	if drain.PredecessorStart.Accepted() {
		return client, current, client.verifyPrivateUpgradePredecessor(ctx, root, drain.PredecessorStart)
	}
	observation, err := client.ObservePrivateEndpoint(ctx)
	if err != nil {
		return nil, current, err
	}
	if observation.ready() {
		return client, current, nil
	}
	if err = requirePrivateUpgradeColdPair(drain); err != nil {
		return nil, current, err
	}
	// Cold launch uses the exact saved pair; an installed observation transport
	// is not permission to label another daemon as this predecessor.
	if err = client.Close(); err != nil {
		return nil, current, err
	}
	options.RuntimeClientExecutable = drain.Predecessor.ClientExecutable
	client, err = bindRecordedPredecessorTransport(ctx, root.Root(), drain.Predecessor, options)
	if err != nil {
		return nil, current, err
	}
	current, err = client.startPrivateUpgradePredecessor(ctx, root, drain, observation)
	if err != nil {
		return nil, current, err
	}
	return client, current, client.verifyPrivateUpgradePredecessor(ctx, root, current.PredecessorStart)
}

func requirePrivateUpgradeColdPair(drain drainrecord.Record) error {
	pair := drainrecord.Pair{ClientExecutable: drain.Predecessor.ClientExecutable, DaemonExecutable: drain.Predecessor.DaemonExecutable}
	missing, err := upgradepair.Missing(pair)
	if err != nil || missing {
		return upgradestate.Pending("predecessor_pair_missing", prooferr.Classify(protocol.ErrBinding, err))
	}
	return upgradepair.Validate(pair)
}

func (c *Client) preparePrivateUpgradeColdStart(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, observation PrivateEndpointObservation) (restorearchive.Source, error) {
	if err := requirePrivateUpgradeColdState(ctx, root, drain, c.options); err != nil {
		return restorearchive.Source{}, err
	}
	if err := c.requireStoppedPrivateCallback(observation); err != nil {
		return restorearchive.Source{}, err
	}
	owner, ok := c.options.DaemonWaitOwner.(DaemonWaitQuiescenceOwner)
	if !ok {
		return restorearchive.Source{}, ErrInfrastructureOwnerRequired
	}
	if err := owner.RequireRootDaemonWaitQuiescence(ctx, root.Root()); err != nil {
		// The infrastructure owner authenticates its own pending provenance.
		// Adding a generic pending sibling would hide or invalidate that scope.
		return restorearchive.Source{}, &upgradestate.PrivateUpgradeError{ReasonCode: "predecessor_custody_unavailable", Err: err}
	}
	if err := c.checkStoppedPrivateCallbackRestore(ctx, root.Root(), drain.Predecessor, c); err != nil {
		return restorearchive.Source{}, err
	}
	resolution, err := c.resolution()
	if err != nil {
		return restorearchive.Source{}, err
	}
	restore, err := ObservePrivateRestore(ctx, root, drain.Predecessor, resolution)
	if err != nil || restore.Presence() != PrivateRestorePresent {
		return restorearchive.Source{}, errors.Join(protocol.ErrPrivateRestoreLayout, err)
	}
	if err = c.closeRefusedPrivateEndpoint(ctx, observation); err != nil {
		return restorearchive.Source{}, err
	}
	if err = c.preparePrivateDaemonStart(ctx, root.Root()); err != nil {
		return restorearchive.Source{}, err
	}
	return restore.Source(), nil
}

func requirePrivateUpgradeColdState(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, options Options) error {
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return err
	}
	if drain.Phase != upgradestate.UpgradeDraining {
		return protocol.ErrBinding
	}
	facts, err := reselection.LoadFacts(root.Root(), drain)
	if err != nil {
		return err
	}
	if facts.AliasPresent || facts.AliasPublishing || facts.RuntimeRestartPending {
		return protocol.ErrBinding
	}
	return requirePrivateUpgradeColdPair(drain)
}

func (c *Client) startPrivateUpgradePredecessor(ctx context.Context, root taskdir.RootPin, drain drainrecord.Record, observation PrivateEndpointObservation) (drainrecord.Record, error) {
	if drain.PredecessorStart.Accepted() || c.options.DaemonStartGuard == nil {
		return drain, ErrInfrastructureOwnerRequired
	}
	if _, ok := c.options.DaemonWaitOwner.(DaemonWaitBirthOwner); !ok {
		return drain, ErrInfrastructureOwnerRequired
	}
	if _, ok := c.options.DaemonWaitOwner.(DaemonWaitSettlementOwner); !ok {
		return drain, ErrInfrastructureOwnerRequired
	}
	source, err := c.preparePrivateUpgradeColdStart(ctx, root, drain, observation)
	if err != nil {
		return drain, err
	}
	boot, err := bootid.Current()
	if err != nil || bootid.Compare(boot, boot) != bootid.Same {
		return drain, upgradestate.Pending("predecessor_boot_unknown", errors.Join(protocol.ErrUnknown, err))
	}
	accepted := drain
	accepted.PredecessorStart = drainrecord.PredecessorStart{Version: 1, BootID: boot}
	if err = replacePrivateUpgrade(ctx, root, drain, accepted, c.options); err != nil {
		return drain, c.settlePrivateUpgradePredecessorAcceptance(context.WithoutCancel(ctx), root, drain, accepted, err)
	}
	scope := privateUpgradePredecessorStart{root: root, record: accepted, client: c, source: source}
	options := c.options
	options.DaemonStartGuard = privateUpgradePredecessorGuard{scope: scope, guard: options.DaemonStartGuard}
	started, startErr := startDaemonWithAuthorization(ctx, root.Root(), drain.Predecessor.DaemonExecutable, drain.Predecessor.ConfigPath, filepath.Dir(drain.Predecessor.ConfigPath), options, &scope)
	if started.done != nil {
		updated, birthErr := c.recordPrivateUpgradePredecessorBirth(context.WithoutCancel(ctx), root, accepted, started)
		return updated, errors.Join(startErr, birthErr)
	}
	if !started.attempted || started.notStarted {
		rollbackErr := c.releasePrivateUpgradePredecessorUnstarted(context.WithoutCancel(ctx), root, drain, accepted, started)
		return drain, errors.Join(startErr, rollbackErr)
	}
	return accepted, errors.Join(upgradestate.Pending("predecessor_birth_unknown", protocol.ErrUnknown), startErr)
}

// Only this live invocation can prove canonical Start was never entered. An
// ambiguous write is read back but never authorizes a launch on failed durability.
func (c *Client) settlePrivateUpgradePredecessorAcceptance(ctx context.Context, root taskdir.RootPin, before, accepted drainrecord.Record, cause error) error {
	winner, found, err := drainread.Read(root, accepted.OperationID)
	if err != nil || !found || winner != before && winner != accepted {
		return prooferr.Classify(protocol.ErrBinding, cause, err)
	}
	if winner == before {
		return cause
	}
	return errors.Join(cause, c.releasePrivateUpgradePredecessorUnstarted(ctx, root, before, accepted, privateDaemonStart{}))
}

func (c *Client) releasePrivateUpgradePredecessorUnstarted(ctx context.Context, root taskdir.RootPin, before, accepted drainrecord.Record, started privateDaemonStart) error {
	if started.done != nil || started.attempted && !started.notStarted || before.PredecessorStart.Accepted() {
		return protocol.ErrBinding
	}
	candidate := before
	candidate.PredecessorStart = accepted.PredecessorStart
	if candidate != accepted || accepted.PredecessorStart.PID != 0 {
		return protocol.ErrBinding
	}
	return guardPrivateGeneration(ctx, root.Root(), c.options.PrivateGenerationGuard, func() error {
		if err := requirePrivateUpgradeAuthority(ctx, root, c.options); err != nil {
			return err
		}
		winner, found, err := drainread.Read(root, accepted.OperationID)
		if err != nil || !found || winner != accepted {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
		return writePrivateUpgradeReplacement(root, before)
	})
}

func (c *Client) recordPrivateUpgradePredecessorBirth(ctx context.Context, root taskdir.RootPin, accepted drainrecord.Record, started privateDaemonStart) (drainrecord.Record, error) {
	birth, err := birthfuture.Await(ctx, started.birthReady, started.birth)
	if err != nil {
		return accepted, upgradestate.Pending("predecessor_birth_unknown", err)
	}
	updated := accepted
	updated.PredecessorStart.PID, updated.PredecessorStart.ProcessStart = birth.PID(), birth.StartToken()
	if err = replacePrivateUpgrade(ctx, root, accepted, updated, c.options); err != nil {
		return accepted, err
	}
	return updated, nil
}

func (c *Client) verifyPrivateUpgradePredecessor(ctx context.Context, root taskdir.RootPin, receipt drainrecord.PredecessorStart) error {
	birth, err := upgradebirth.Predecessor(ctx, root.Root(), receipt, c.observeUpgradeWait)
	if err != nil {
		return err
	}
	if err = waitPrivateReadyWithProbe(ctx, c, c.options.ObservationTimeout, false, c.runtimeRestartReadiness); err != nil {
		return err
	}
	pid, found, err := c.privateDaemonPID()
	if err != nil || !found || pid != birth.PID() {
		return upgradestate.Pending("predecessor_pid_mismatch", prooferr.Classify(protocol.ErrBinding, err))
	}
	present, err := processwatch.ProcessPresent(birth)
	if err != nil || !present {
		return upgradestate.Pending("predecessor_not_ready", errors.Join(protocol.ErrUnknown, err))
	}
	return nil
}

// The adapter adds only final local validation inside the actual resident Start
// guard. It calls the canonical callback only after validation succeeds, so a
// refusal leaves that callback unentered and definitely does not create a child.
type privateUpgradePredecessorGuard struct {
	scope privateUpgradePredecessorStart
	guard DaemonStartGuard
}

func (guard privateUpgradePredecessorGuard) GuardDaemonStart(ctx context.Context, root string, start func() error) error {
	return guard.guard.GuardDaemonStart(ctx, root, func() error {
		if err := guard.scope.validateSources(ctx, root); err != nil {
			return err
		}
		return start()
	})
}

type privateUpgradePredecessorStart struct {
	root   taskdir.RootPin
	record drainrecord.Record
	client *Client
	source restorearchive.Source
}

func (scope *privateUpgradePredecessorStart) authorizeStart(ctx context.Context, root string) error {
	if scope == nil || scope.client == nil || root != scope.root.Root() || !scope.record.PredecessorStart.Accepted() || scope.record.PredecessorStart.PID != 0 {
		return protocol.ErrBinding
	}
	return requirePrivateUpgradeColdState(ctx, scope.root, scope.record, scope.client.options)
}

// No transport command, custody query, or nested resident guard may run here.
func (scope *privateUpgradePredecessorStart) validateSources(ctx context.Context, root string) error {
	if err := scope.authorizeStart(ctx, root); err != nil {
		return err
	}
	boot, err := bootid.Current()
	if err != nil || bootid.Compare(scope.record.PredecessorStart.BootID, boot) != bootid.Same {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	resolution, err := scope.client.resolution()
	if err != nil {
		return err
	}
	restore, err := ObservePrivateRestore(ctx, scope.root, scope.record.Predecessor, resolution)
	if err != nil || restore.Presence() != PrivateRestorePresent || restore.Source() != scope.source {
		return upgradestate.Pending("predecessor_restore_changed", errors.Join(protocol.ErrPrivateRestoreLayout, err))
	}
	if err = scope.client.requireStoppedPrivateCallback(PrivateEndpointObservation{state: PrivateEndpointAbsent}); err != nil {
		return err
	}
	path, err := endpointprobe.SocketPath(scope.record.Predecessor.Endpoint)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(path); !prooferr.DecisionIs(err, os.ErrNotExist) {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return ctx.Err()
}
