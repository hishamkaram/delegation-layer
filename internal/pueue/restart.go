package pueue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/birthfuture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartclosure"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/endpointprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartfailure"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func requireRuntimeRestartBootstrapEX(ctx context.Context, root string) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	bootstrap, tagged := ctx.Value(privateBootstrapEXKey{}).(*privateBootstrapEX)
	if !tagged || bootstrap == nil || bootstrap.root != root {
		return fmt.Errorf("%w: runtime restart requires the actual root bootstrap EX", protocol.ErrBinding)
	}
	if err := bootstrap.consume(nil); err != nil {
		return err
	}
	identity, err := checkedBootstrapIdentity(root, bootstrap.lock.file)
	if err != nil || identity != bootstrap.identity {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}

func (c *Client) acceptPrivateRuntimeRestart(ctx context.Context, root string, from restartstate.RuntimeRestartReference, process processid.Identity, historicalClosure bool, jobs []queuestatus.Job) (restartrecord.Record, error) {
	if c == nil || c.options.PrivateRuntimeRestartAuthorizer == nil {
		return restartrecord.Record{}, restartstate.ErrPrivateRuntimeRestartAuthorization
	}
	if err := requireRuntimeRestartBootstrapEX(ctx, root); err != nil {
		return restartrecord.Record{}, err
	}
	candidate := restartrecord.Record{From: from, Binding: c.binding, Phase: restartstate.RuntimeRestartRequested, OldPID: process.PID, OldProcessStart: process.StartToken, HistoricalClosureRequired: historicalClosure}
	if err := restartrecord.Validate(root, candidate); err != nil {
		return restartrecord.Record{}, err
	}
	if err := c.options.PrivateRuntimeRestartAuthorizer(ctx, root, from, c.binding, append([]queuestatus.Job(nil), jobs...)); err != nil {
		return restartrecord.Record{}, err
	}
	var accepted restartrecord.Record
	err := guardPrivateGeneration(ctx, root, c.options.PrivateGenerationGuard, func() error {
		var err error
		accepted, err = acceptPrivateRuntimeRestartRecord(ctx, root, candidate)
		return err
	})
	return accepted, err
}

func acceptPrivateRuntimeRestartRecord(ctx context.Context, root string, candidate restartrecord.Record) (restartrecord.Record, error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root); err != nil {
		return restartrecord.Record{}, err
	}
	published, found, err := bindingrecord.Read(root)
	if err != nil || !found || published != candidate.Binding {
		return restartrecord.Record{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	current, found, err := bootstraprecord.Read(root)
	if err != nil {
		return restartrecord.Record{}, err
	}
	if found && current.RuntimeRestart != nil && current.RuntimeRestart.From == candidate.From {
		return replaceRuntimeRestartAcceptance(root, current, candidate)
	}
	if err = runtimeRestartAcceptanceAvailable(ctx, root, candidate.From, candidate.Binding); err != nil {
		return restartrecord.Record{}, err
	}
	if found {
		return replaceRuntimeRestartAcceptance(root, current, candidate)
	}
	data, err := bootstraprecord.MarshalRuntimeRestart(candidate)
	if err == nil {
		err = recordfile.Publish(filepath.Join(root, privatepath.SupervisorDirectory), bootstraprecord.Path(root), data)
	}
	return candidate, err
}

func runtimeRestartAcceptanceAvailable(ctx context.Context, root string, from restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef) error {
	migration, err := generationhistory.Pending(root)
	if err != nil {
		return err
	}
	if migration {
		return &restartstate.PrivateRuntimeRestartError{ReasonCode: "competing_transition", Err: ErrPrivateSupervisorTransitionIncomplete}
	}
	if err = runtimeRestartRecoveryAvailable(ctx, root, from, binding); err != nil {
		return err
	}
	_, publishing, err := identityrecord.ReadPublication(root)
	if err != nil {
		return err
	}
	if publishing {
		return &restartstate.PrivateRuntimeRestartError{ReasonCode: "competing_transition", Err: ErrPrivateSupervisorTransitionIncomplete}
	}
	return nil
}

func runtimeRestartRecoveryAvailable(ctx context.Context, root string, from restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef) error {
	alias, present, err := recoveryconfig.ReadAlias(root)
	if err != nil {
		return err
	}
	publishing, err := recoveryconfig.ObservationConflict(root, present)
	if err != nil {
		return err
	}
	if publishing {
		return &restartstate.PrivateRuntimeRestartError{ReasonCode: "competing_transition", Err: ErrPrivateSupervisorTransitionIncomplete}
	}
	if !present {
		return nil
	}
	// The mandatory root-wide authorizer has already succeeded while this EX
	// remains held. Reuse the alias owner's read-only retirement predicate; this
	// callback revalidates that scope, never supplies default quiescence policy.
	facts, err := runtimeRestartAliasFacts(ctx, root, from, binding)
	if err != nil {
		return err
	}
	return authorizeObservedPrivateRecoveryAliasRetirement(ctx, root, binding, &alias.Record, func(observation context.Context) error {
		return requireRuntimeRestartBootstrapEX(observation, root)
	}, facts)
}

func replaceRuntimeRestartAcceptance(root string, current bootstraprecord.Record, candidate restartrecord.Record) (restartrecord.Record, error) {
	if current.RuntimeRestart == nil {
		return restartrecord.Record{}, ErrPrivateSupervisorTransitionIncomplete
	}
	previous := *current.RuntimeRestart
	replay, err := restartrecord.AcceptanceReplay(previous, candidate)
	if err != nil {
		return restartrecord.Record{}, err
	}
	if replay {
		// An earlier acceptance may have been renamed in before its barrier
		// failed; it is accepted again only once the directory proves it.
		if err := recordfile.Acknowledge(filepath.Join(root, privatepath.SupervisorDirectory)); err != nil {
			return restartrecord.Record{}, err
		}
		return previous, nil
	}
	if err := writeRuntimeRestartReplacement(root, candidate); err != nil {
		return restartrecord.Record{}, err
	}
	return candidate, nil
}

func writeRuntimeRestartReplacement(root string, candidate restartrecord.Record) error {
	data, err := bootstraprecord.MarshalRuntimeRestart(candidate)
	if err != nil {
		return err
	}
	return recordfile.Replace(filepath.Join(root, privatepath.SupervisorDirectory), bootstraprecord.Path(root),
		".private-runtime-restart-", "private runtime restart journal", data, true)
}

// RequireRuntimeRestartBootstrap validates the borrowed live bootstrap EX.
// It neither acquires a lock nor grants startup or generation authority.
func RequireRuntimeRestartBootstrap(ctx context.Context, root string) error {
	return requireRuntimeRestartBootstrapEX(ctx, root)
}

// PrepareRuntimeRestartWithLock opens only the exact published installed pair.
// The caller retains the actual existing bootstrap EX. Unlike ordinary
// preparation this permits its matching runtime fence, never config repair,
// provisioning, identity replay, daemon startup, or another transition.
func PrepareRuntimeRestartWithLock(ctx context.Context, root string, from restartstate.RuntimeRestartReference, options Options) (*Client, error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root); err != nil {
		return nil, err
	}
	if err := restartstate.ValidateReference(from); err != nil {
		return nil, err
	}
	bootstrap, found, err := bootstraprecord.Read(root)
	if err != nil {
		return nil, err
	}
	if found && bootstrap.RuntimeRestart == nil {
		return nil, ErrPrivateSupervisorTransitionIncomplete
	}
	if bootstraprecord.RuntimePending(bootstrap) && bootstrap.RuntimeRestart.From != from {
		return nil, restartstate.ReferenceNotRetained()
	}
	binding, present, err := bindingrecord.Read(root)
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, ErrPrivateSupervisorNotInitialized
	}
	if bootstrap.RuntimeRestart != nil && bootstrap.RuntimeRestart.From == from && bootstrap.RuntimeRestart.Binding != binding {
		return nil, protocol.ErrBinding
	}
	client, pairErr, err := preparePublishedPrivatePair(ctx, binding, options)
	return client, errors.Join(pairErr, err)
}

// QuiesceForRuntimeRestart accepts or reconciles exactly one restart intent.
// Infrastructure supplies the current startup authority in the required
// authorizer and retains the daemon's actual Wait. This method proves only the
// recorded process/endpoint closure; it never retires or joins a resident.
func (c *Client) QuiesceForRuntimeRestart(ctx context.Context, root string, from restartstate.RuntimeRestartReference) (restartstate.PrivateRuntimeRestartObservation, error) {
	if err := c.validateRuntimeRestartClient(ctx, root, from); err != nil {
		return restartstate.PrivateRuntimeRestartObservation{}, err
	}
	bootstrap, found, err := bootstraprecord.Read(root)
	if err != nil {
		return restartstate.PrivateRuntimeRestartObservation{}, err
	}
	if found && bootstrap.RuntimeRestart == nil {
		return restartstate.PrivateRuntimeRestartObservation{}, ErrPrivateSupervisorTransitionIncomplete
	}
	if bootstrap.RuntimeRestart != nil && bootstrap.RuntimeRestart.From == from {
		// Reconciliation may stop the daemon on this retained intent alone.
		if err = recordfile.Acknowledge(filepath.Join(root, privatepath.SupervisorDirectory)); err != nil {
			return restartstate.PrivateRuntimeRestartObservation{}, err
		}
		return c.reconcileRuntimeRestartQuiescence(ctx, root, *bootstrap.RuntimeRestart)
	}
	if bootstraprecord.RuntimePending(bootstrap) {
		return restartstate.PrivateRuntimeRestartObservation{}, restartstate.ReferenceNotRetained()
	}
	snapshot, observation, err := privateClientObserveSnapshot(ctx, c, false)
	if err != nil {
		return restartstate.PrivateRuntimeRestartObservation{}, err
	}
	if !observation.ready() {
		return restartstate.PrivateRuntimeRestartObservation{}, prooferr.Classify(protocol.ErrBinding, observation.projectedError())
	}
	process, historicalClosure, err := c.captureRuntimeRestartPredecessor(ctx, root)
	if err != nil {
		return restartstate.PrivateRuntimeRestartObservation{}, err
	}
	record, err := c.acceptPrivateRuntimeRestart(ctx, root, from, process, historicalClosure, snapshot.Jobs)
	if err != nil {
		return restartstate.PrivateRuntimeRestartObservation{}, err
	}
	return c.quiesceRuntimeRestartDaemon(ctx, root, record, true)
}

func (c *Client) validateRuntimeRestartClient(ctx context.Context, root string, from restartstate.RuntimeRestartReference) error {
	if err := requireRuntimeRestartBootstrapEX(ctx, root); err != nil {
		return err
	}
	if err := restartstate.ValidateReference(from); err != nil {
		return err
	}
	if c == nil || c.options.PrivateRuntimeRestartAuthorizer == nil {
		return restartstate.ErrPrivateRuntimeRestartAuthorization
	}
	if c.options.ControlOwnerExecutable == "" {
		return ErrInfrastructureOwnerRequired
	}
	if !supervisorroot.IsPrivateConfig(root, c.binding.ConfigPath) || c.runtimeBinding != c.binding {
		return protocol.ErrBinding
	}
	if err := c.verify(ctx); err != nil {
		return err
	}
	published, found, err := bindingrecord.Read(root)
	if err != nil || !found || published != c.binding {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	identity, found, err := identityrecord.ReadDaemon(filepath.Join(root, privatepath.SupervisorDirectory))
	if err != nil || !found || !migration.MatchesBinding(identity, c.binding) {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}

// captureRuntimeRestartPredecessor returns the exact daemon and whether its
// custody was qualified through released predecessors, which then requires
// historical closure before daemon_closed.
func (c *Client) captureRuntimeRestartPredecessor(ctx context.Context, root string) (processid.Identity, bool, error) {
	owner, ok := c.options.DaemonWaitOwner.(DaemonWaitCustodyOwner)
	if !ok {
		return processid.Identity{}, false, ErrInfrastructureOwnerRequired
	}
	pid, found, err := c.privateDaemonPID()
	if err != nil || !found {
		return processid.Identity{}, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	// Use the canonical native identity, including Darwin's stable uniqueid.
	// The PID file alone cannot identify a child or establish Wait custody.
	birth, err := processwatch.ObserveProcess(pid)
	if err != nil {
		return processid.Identity{}, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	// These registry ports acquire the resident mutex themselves. They must run
	// before acceptance, outside the non-reentrant generation commit callback.
	qualified := false
	if restart, extended := owner.(DaemonWaitRestartCustodyOwner); extended {
		qualified, err = restart.RequireRuntimeRestartCustody(ctx, root, birth)
	} else {
		err = owner.RequireDaemonWaitCustody(ctx, root, birth)
	}
	if err == nil && qualified {
		// No Wait handle names this daemon here: only the authenticated endpoint
		// peer, bound to the recorded PID and start token, identifies it.
		err = c.requireRuntimeRestartPeer(ctx, birth)
	}
	if err != nil {
		// The host classifies leaves: only a pure custody refusal becomes the
		// typed reason; joined observation or cleanup faults stay faults.
		return processid.Identity{}, false, &restartstate.PrivateRuntimeRestartError{ReasonCode: "runtime_restart_custody_unavailable", Err: err}
	}
	return processid.Identity{PID: birth.PID(), StartToken: birth.StartToken()}, qualified, nil
}

func (c *Client) requireRuntimeRestartPeer(ctx context.Context, birth processidentity.ProcessRef) error {
	target, err := c.observeExecutionTarget(ctx)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	if target.state != ExecutionTargetRunning {
		return protocol.ErrBinding
	}
	// Token encodings differ by observer; compare canonical incarnations.
	peer, err := processidentity.NewProcessRef(target.pid, target.startToken)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	same, err := processidentity.SameProcess(peer, birth)
	if err != nil || !same {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}

func (c *Client) reconcileRuntimeRestartQuiescence(ctx context.Context, root string, record restartrecord.Record) (restartstate.PrivateRuntimeRestartObservation, error) {
	if record.Binding != c.binding {
		return record.Observation(), protocol.ErrBinding
	}
	switch record.Phase {
	case restartstate.RuntimeRestartDaemonClosed, restartstate.RuntimeRestartSuccessorAccepted, restartstate.RuntimeRestartReady:
		// Reconciliation never turns the successor into another predecessor.
		return record.Observation(), nil
	case restartstate.RuntimeRestartRequested, restartstate.RuntimeRestartShutdownPending:
		snapshot, observation, err := privateClientObserveSnapshot(ctx, c, false)
		if err != nil {
			return record.Observation(), err
		}
		if err = c.options.PrivateRuntimeRestartAuthorizer(ctx, root, record.From, c.binding, append([]queuestatus.Job(nil), snapshot.Jobs...)); err != nil {
			return record.Observation(), err
		}
		if err = runtimeRestartAcceptanceAvailable(ctx, root, record.From, c.binding); err != nil {
			return record.Observation(), err
		}
		return c.quiesceRuntimeRestartDaemon(ctx, root, record, observation.ready())
	default:
		return record.Observation(), protocol.ErrBinding
	}
}

func (c *Client) quiesceRuntimeRestartDaemon(ctx context.Context, root string, record restartrecord.Record, reachable bool) (restartstate.PrivateRuntimeRestartObservation, error) {
	process := processid.Identity{PID: record.OldPID, StartToken: record.OldProcessStart}
	absent, err := c.privateProcessUnavailable(process)
	if err != nil {
		return record.Observation(), err
	}
	if !absent {
		if !reachable {
			return record.Observation(), restartstate.Pending("daemon_shutdown_pending", nil)
		}
		if err = c.requireRuntimeRestartPredecessor(process); err != nil {
			return record.Observation(), err
		}
		if err = guardPrivateGeneration(ctx, root, c.options.PrivateGenerationGuard, func() error {
			return claimRuntimeRestartShutdown(ctx, root)
		}); err != nil {
			return record.Observation(), err
		}
		command, shutdownErr := c.runtimeRestartShutdown(ctx)
		if command.invoked && record.Phase != restartstate.RuntimeRestartShutdownPending {
			pending := record
			pending.Phase = restartstate.RuntimeRestartShutdownPending
			if err = c.replaceRuntimeRestartRecord(ctx, root, record, pending); err != nil {
				return record.Observation(), errors.Join(err, shutdownErr)
			}
			record = pending
		}
		if shutdownErr != nil {
			return record.Observation(), shutdownErr
		}
		if !command.dispatched {
			return record.Observation(), errors.Join(protocol.ErrUnknown, restartstate.ErrPrivateRuntimeRestartPending)
		}
	}
	if err = c.waitUnavailableWithProcess(ctx, process); err != nil {
		return record.Observation(), restartstate.Pending("daemon_shutdown_pending", err)
	}
	return c.commitRuntimeRestartDaemonClosed(ctx, root, record)
}

// commitRuntimeRestartDaemonClosed runs only after exact daemon and endpoint
// absence. A qualified restart additionally requires every earlier resident
// closed, because one of them may still be reaping that daemon's Wait.
func (c *Client) commitRuntimeRestartDaemonClosed(ctx context.Context, root string, record restartrecord.Record) (restartstate.PrivateRuntimeRestartObservation, error) {
	if record.HistoricalClosureRequired {
		owner, ok := c.options.DaemonWaitOwner.(DaemonWaitRestartCustodyOwner)
		if !ok {
			return record.Observation(), ErrInfrastructureOwnerRequired
		}
		if err := restartclosure.Wait(ctx, root, owner); err != nil {
			return record.Observation(), err
		}
	}
	closed := record
	closed.Phase = restartstate.RuntimeRestartDaemonClosed
	if err := c.replaceRuntimeRestartRecord(ctx, root, record, closed); err != nil {
		return record.Observation(), err
	}
	return closed.Observation(), nil
}

func claimRuntimeRestartShutdown(ctx context.Context, root string) error {
	if err := requireRuntimeRestartBootstrapEX(ctx, root); err != nil {
		return err
	}
	bootstrap, ok := ctx.Value(privateBootstrapEXKey{}).(*privateBootstrapEX)
	if !ok || bootstrap == nil {
		return protocol.ErrBinding
	}
	return bootstrap.consume(func() error {
		if bootstrap.runtimeShutdownAttempted {
			return restartstate.Pending("daemon_shutdown_pending", nil)
		}
		// This scope owns one attempt, including a proven pre-Start failure.
		// Only another independent EX acquisition can admit another attempt.
		bootstrap.runtimeShutdownAttempted = true
		return nil
	})
}

func (c *Client) runtimeRestartShutdown(ctx context.Context) (privateShutdownCommand, error) {
	proof := &controlCommandSettlement{}
	command, err := c.shutdownCommand(ctx, proof)
	if err == nil {
		if !command.dispatched || command.result.ExitCode != 0 {
			return command, protocol.ErrUnknown
		}
		return command, nil
	}
	return command, restartfailure.Shutdown(err, proof.permitsOrdinaryFailure)
}

func (c *Client) requireRuntimeRestartPredecessor(process processid.Identity) error {
	pid, found, err := c.privateDaemonPID()
	if err != nil || !found || pid != process.PID {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	absent, err := c.privateProcessUnavailable(process)
	if err != nil || absent {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}

func (c *Client) replaceRuntimeRestartRecord(ctx context.Context, root string, expected, replacement restartrecord.Record) error {
	if err := restartrecord.Validate(root, replacement); err != nil {
		return err
	}
	if err := restartrecord.ValidateRetirementTransition(expected, replacement); err != nil {
		return err
	}
	return guardPrivateGeneration(ctx, root, c.options.PrivateGenerationGuard, func() error {
		if err := requireRuntimeRestartBootstrapEX(ctx, root); err != nil {
			return err
		}
		current, found, err := bootstraprecord.Read(root)
		if err != nil || !found || current.RuntimeRestart == nil || !restartrecord.Same(*current.RuntimeRestart, expected) {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
		published, found, err := bindingrecord.Read(root)
		if err != nil || !found || published != expected.Binding || replacement.Binding != expected.Binding || replacement.From != expected.From || replacement.HistoricalClosureRequired != expected.HistoricalClosureRequired {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
		return writeRuntimeRestartReplacement(root, replacement)
	})
}

// StartRuntimeRestartSuccessor completes only this accepted handoff. Required
// infrastructure authorization proves exact original-owner closure and outside
// provenance; a correlation token can never provide either fact. The actual
// Start still uses the canonical observed resident start guard and sole Wait.
func (c *Client) StartRuntimeRestartSuccessor(ctx context.Context, root string, from, successor restartstate.RuntimeRestartReference) (restartstate.PrivateRuntimeRestartObservation, error) {
	record, err := c.runtimeRestartSuccessorRecord(ctx, root, from, successor)
	if err != nil {
		return record.Observation(), err
	}
	if record.Phase == restartstate.RuntimeRestartSuccessorAccepted && record.Successor != successor {
		record, err = c.retireRuntimeRestartSuccessor(ctx, root, record, successor)
		if err != nil {
			return record.Observation(), err
		}
	}
	if record.Phase == restartstate.RuntimeRestartReady {
		return record.Observation(), nil
	}
	if record.Phase != restartstate.RuntimeRestartDaemonClosed && record.Phase != restartstate.RuntimeRestartSuccessorAccepted {
		return record.Observation(), restartstate.Pending("daemon_shutdown_pending", nil)
	}
	if err = c.authorizeRuntimeRestartSuccessor(ctx, root, record, successor); err != nil {
		return record.Observation(), err
	}
	if record.Phase == restartstate.RuntimeRestartSuccessorAccepted {
		if record.NewPID == 0 {
			// Acceptance/Start ambiguity survives a caller or owner crash. A
			// fresh PID-file read cannot recover canonical birth/Wait custody.
			return record.Observation(), restartstate.Pending("successor_birth_unknown", protocol.ErrUnknown)
		}
		scope := &privateRuntimeRestartStart{root: root, record: record}
		err = c.completeRuntimeRestartReady(ctx, root, scope)
		return scope.record.Observation(), err
	}
	return c.startRuntimeRestartSuccessor(ctx, root, record, successor)
}

func (c *Client) startRuntimeRestartSuccessor(ctx context.Context, root string, record restartrecord.Record, successor restartstate.RuntimeRestartReference) (restartstate.PrivateRuntimeRestartObservation, error) {
	if err := c.requireRuntimeRestartSuccessorPorts(); err != nil {
		return record.Observation(), err
	}
	if err := c.requireRuntimeRestartRetiredClosed(ctx, record); err != nil {
		return record.Observation(), err
	}
	if err := c.requireRuntimeRestartOldClosed(ctx, record); err != nil {
		return record.Observation(), err
	}
	accepted := record
	accepted.Phase, accepted.Successor = restartstate.RuntimeRestartSuccessorAccepted, successor
	if err := bootstraprecord.ReserveBirth(accepted); err != nil {
		return record.Observation(), err
	}
	if err := c.replaceRuntimeRestartRecord(ctx, root, record, accepted); err != nil {
		return record.Observation(), err
	}
	scope := &privateRuntimeRestartStart{root: root, record: accepted}
	err := c.startPrivateForRuntime(ctx, root, scope)
	return scope.record.Observation(), err
}

func (c *Client) runtimeRestartSuccessorRecord(ctx context.Context, root string, from, successor restartstate.RuntimeRestartReference) (restartrecord.Record, error) {
	if err := c.validateRuntimeRestartClient(ctx, root, from); err != nil {
		return restartrecord.Record{}, err
	}
	if err := restartstate.ValidateReference(successor); err != nil || successor == from {
		return restartrecord.Record{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	bootstrap, found, err := bootstraprecord.Read(root)
	if err != nil {
		return restartrecord.Record{}, err
	}
	if !found || bootstrap.RuntimeRestart == nil || bootstrap.RuntimeRestart.From != from {
		return restartrecord.Record{}, restartstate.ReferenceNotRetained()
	}
	// The successor is retired, started or reported ready from this handoff.
	if err = recordfile.Acknowledge(filepath.Join(root, privatepath.SupervisorDirectory)); err != nil {
		return restartrecord.Record{}, err
	}
	record := *bootstrap.RuntimeRestart
	if record.Binding != c.binding {
		return record, protocol.ErrBinding
	}
	if record.Successor != "" && record.Successor != successor && record.Phase != restartstate.RuntimeRestartSuccessorAccepted {
		return record, restartstate.ReferenceNotRetained()
	}
	return record, nil
}

// The accepted record is the durable intent throughout shutdown. Only after
// exact daemon/endpoint absence is its birth moved into the closed witness chain.
func (c *Client) retireRuntimeRestartSuccessor(ctx context.Context, root string, record restartrecord.Record, successor restartstate.RuntimeRestartReference) (restartrecord.Record, error) {
	if c.options.PrivateRuntimeRestartRetirementAuthorizer == nil {
		return record, restartstate.ErrPrivateRuntimeRestartAuthorization
	}
	if err := c.requireRuntimeRestartSuccessorPorts(); err != nil {
		return record, err
	}
	retired, err := restartrecord.RetireSuccessor(record)
	if err != nil {
		return record, err
	}
	future := retired
	future.Phase, future.Successor = restartstate.RuntimeRestartSuccessorAccepted, successor
	if err = bootstraprecord.ReserveBirth(future); err != nil {
		return record, err
	}
	if err = c.options.PrivateRuntimeRestartRetirementAuthorizer(ctx, root, record.From, record.Successor, successor, record.Binding); err != nil {
		return record, err
	}
	if err = c.requireRuntimeRestartOldProcessClosed(ctx, record); err != nil {
		return record, err
	}
	if err = c.requireRuntimeRestartRetiredClosed(ctx, record); err != nil {
		return record, err
	}
	process := processid.Identity{PID: record.NewPID, StartToken: record.NewProcessStart}
	absent, err := c.privateProcessUnavailable(process)
	if err != nil {
		return record, err
	}
	var jobs []queuestatus.Job
	reachable := false
	if !absent {
		snapshot, observation, observeErr := privateClientObserveSnapshot(ctx, c, false)
		if observeErr != nil {
			return record, observeErr
		}
		if !observation.ready() {
			return record, restartstate.ShutdownPending(observation.projectedError())
		}
		jobs, reachable = snapshot.Jobs, observation.ready()
	}
	// An exact already-absent birth is the only justification for an empty
	// queue observation here. The full root authorizer still reconciles tasks,
	// inspections and workspaces, including a retry after shutdown-before-CAS.
	if err = c.authorizeRuntimeRestartRetirementQuiescence(ctx, root, record, jobs); err != nil {
		return record, err
	}
	if err = c.closeRuntimeRestartRetiredDaemon(ctx, root, process, reachable); err != nil {
		return record, err
	}
	if err = c.replaceRuntimeRestartRecord(ctx, root, record, retired); err != nil {
		return record, err
	}
	return retired, nil
}

func (c *Client) authorizeRuntimeRestartRetirementQuiescence(ctx context.Context, root string, record restartrecord.Record, jobs []queuestatus.Job) error {
	if err := c.options.PrivateRuntimeRestartAuthorizer(ctx, root, record.From, record.Binding, append([]queuestatus.Job(nil), jobs...)); err != nil {
		return err
	}
	return runtimeRestartAcceptanceAvailable(ctx, root, record.From, record.Binding)
}

func (c *Client) closeRuntimeRestartRetiredDaemon(ctx context.Context, root string, process processid.Identity, reachable bool) error {
	absent, err := c.privateProcessUnavailable(process)
	if err != nil {
		return err
	}
	if !absent {
		if !reachable {
			return restartstate.Pending("daemon_shutdown_pending", nil)
		}
		if err = c.requireRuntimeRestartPredecessor(process); err != nil {
			return err
		}
		if err = guardPrivateGeneration(ctx, root, c.options.PrivateGenerationGuard, func() error {
			return claimRuntimeRestartShutdown(ctx, root)
		}); err != nil {
			return err
		}
		command, shutdownErr := c.runtimeRestartShutdown(ctx)
		if shutdownErr != nil {
			return shutdownErr
		}
		if !command.dispatched {
			return errors.Join(protocol.ErrUnknown, restartstate.ErrPrivateRuntimeRestartPending)
		}
	}
	if err = c.waitUnavailableWithProcess(ctx, process); err != nil {
		return restartstate.Pending("daemon_shutdown_pending", err)
	}
	return nil
}

func (c *Client) requireRuntimeRestartRetiredClosed(ctx context.Context, record restartrecord.Record) error {
	for _, retired := range record.RetiredSuccessors {
		if err := ctx.Err(); err != nil {
			return err
		}
		absent, err := c.privateProcessUnavailable(processid.Identity{PID: retired.NewPID, StartToken: retired.NewProcessStart})
		if err != nil || !absent {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
	}
	return nil
}

func (c *Client) authorizeRuntimeRestartSuccessor(ctx context.Context, root string, record restartrecord.Record, successor restartstate.RuntimeRestartReference) error {
	if c.options.PrivateRuntimeRestartSuccessorAuthorizer == nil {
		return restartstate.ErrPrivateRuntimeRestartAuthorization
	}
	if err := c.options.PrivateRuntimeRestartSuccessorAuthorizer(ctx, root, record.From, successor, record.Binding); err != nil {
		return err
	}
	if err := c.options.PrivateRuntimeRestartAuthorizer(ctx, root, record.From, record.Binding, nil); err != nil {
		return err
	}
	return runtimeRestartAcceptanceAvailable(ctx, root, record.From, record.Binding)
}

// This owner-local scope is not a public resume permit. Every use checks the
// same immutable accepted record under the still-live actual bootstrap EX.
type privateRuntimeRestartStart struct {
	root   string
	record restartrecord.Record
}

func (scope *privateRuntimeRestartStart) authorizeStart(ctx context.Context, root string) error {
	if scope == nil {
		return refusePendingPrivateRestart(root)
	}
	if scope.root != root || scope.record.Phase != restartstate.RuntimeRestartSuccessorAccepted || scope.record.NewPID != 0 {
		return protocol.ErrBinding
	}
	if err := requireRuntimeRestartBootstrapEX(ctx, root); err != nil {
		return err
	}
	bootstrap, found, err := bootstraprecord.Read(root)
	if err != nil || !found || bootstrap.RuntimeRestart == nil || !restartrecord.Same(*bootstrap.RuntimeRestart, scope.record) {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return bootstraprecord.ReserveBirth(scope.record)
}

func (scope *privateRuntimeRestartStart) recordBirth(ctx context.Context, client *Client, started privateDaemonStart) error {
	birth, err := birthfuture.Await(ctx, started.birthReady, started.birth)
	if err != nil {
		return restartstate.Pending("successor_birth_unknown", err)
	}
	updated := scope.record
	updated.NewPID, updated.NewProcessStart = birth.PID(), birth.StartToken()
	if err = client.replaceRuntimeRestartRecord(ctx, scope.root, scope.record, updated); err != nil {
		return err
	}
	scope.record = updated
	return nil
}

func (c *Client) requireRuntimeRestartOldClosed(ctx context.Context, record restartrecord.Record) error {
	if err := c.requireRuntimeRestartOldProcessClosed(ctx, record); err != nil {
		return err
	}
	process := processid.Identity{PID: record.OldPID, StartToken: record.OldProcessStart}
	path, err := endpointprobe.SocketPath(c.runtimeBinding.Endpoint)
	if err != nil {
		return err
	}
	unavailable, err := c.privateEndpointUnavailable(ctx, path, process, true, true)
	if err != nil {
		return err
	}
	if !unavailable {
		return restartstate.Pending("endpoint_still_available", nil)
	}
	return nil
}

func (c *Client) requireRuntimeRestartOldProcessClosed(ctx context.Context, record restartrecord.Record) error {
	process := processid.Identity{PID: record.OldPID, StartToken: record.OldProcessStart}
	absent, err := c.privateProcessUnavailable(process)
	if err != nil {
		return err
	}
	if !absent {
		return restartstate.Pending("daemon_shutdown_pending", nil)
	}
	return ctx.Err()
}

func (c *Client) completeRuntimeRestartReady(ctx context.Context, root string, scope *privateRuntimeRestartStart) error {
	record := scope.record
	if record.Phase != restartstate.RuntimeRestartSuccessorAccepted || record.NewPID == 0 {
		return protocol.ErrBinding
	}
	if err := c.authorizeRuntimeRestartSuccessor(ctx, root, record, record.Successor); err != nil {
		return err
	}
	birth, err := processidentity.NewProcessRef(record.NewPID, record.NewProcessStart)
	if err != nil {
		return err
	}
	owner, ok := c.options.DaemonWaitOwner.(DaemonWaitCustodyOwner)
	if !ok {
		return ErrInfrastructureOwnerRequired
	}
	if err = owner.RequireDaemonWaitCustody(ctx, root, birth); err != nil {
		return &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_wait_custody_unknown", Err: err}
	}
	present, err := processwatch.ProcessPresent(birth)
	if err != nil || !present {
		return restartstate.Pending("successor_not_ready", errors.Join(protocol.ErrUnknown, err))
	}
	pid, found, err := c.privateDaemonPID()
	if err != nil || !found || pid != birth.PID() {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	if err = c.runtimeRestartReadiness(ctx); err != nil {
		return restartfailure.Readiness(err)
	}
	completed := record
	completed.Phase = restartstate.RuntimeRestartReady
	if err = c.replaceRuntimeRestartRecord(ctx, root, record, completed); err != nil {
		return err
	}
	scope.record = completed
	return nil
}

func (c *Client) requireRuntimeRestartSuccessorPorts() error {
	if c.options.DaemonStartGuard == nil || c.options.PrivateGenerationGuard == nil {
		return ErrInfrastructureOwnerRequired
	}
	if _, ok := c.options.DaemonWaitOwner.(DaemonWaitBirthOwner); !ok {
		return ErrInfrastructureOwnerRequired
	}
	if _, ok := c.options.DaemonWaitOwner.(DaemonWaitCustodyOwner); !ok {
		return ErrInfrastructureOwnerRequired
	}
	return nil
}

func (scope *privateRuntimeRestartStart) releaseUnstarted(ctx context.Context, client *Client) error {
	if scope.record.Phase != restartstate.RuntimeRestartSuccessorAccepted || scope.record.NewPID != 0 {
		return protocol.ErrBinding
	}
	released := scope.record
	released.Phase, released.Successor = restartstate.RuntimeRestartDaemonClosed, ""
	if err := client.replaceRuntimeRestartRecord(ctx, scope.root, scope.record, released); err != nil {
		return err
	}
	scope.record = released
	return nil
}

// Only this exact accepted runtime purpose can observe its alias through its
// own admission fence. Other consumers and every independent transition keep
// their original facts. This grants no mutation or generic resume permission.
func runtimeRestartAliasFacts(ctx context.Context, root string, from restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef) (generationphase.Facts, error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root); err != nil {
		return generationphase.Facts{}, err
	}
	facts, err := generationfacts.Load(root)
	if err != nil {
		return generationphase.Facts{}, err
	}
	bootstrap, _, err := bootstraprecord.Read(root)
	if err != nil {
		return generationphase.Facts{}, err
	}
	if !bootstraprecord.RuntimePending(bootstrap) {
		return facts, nil
	}
	if bootstrap.RuntimeRestart.From != from || bootstrap.RuntimeRestart.Binding != binding {
		return generationphase.Facts{}, restartstate.ReferenceNotRetained()
	}
	_, publishing, err := identityrecord.ReadPublication(root)
	if err != nil || publishing {
		return generationphase.Facts{}, prooferr.Classify(ErrPrivateSupervisorTransitionIncomplete, err)
	}
	// The actual EX, matching authoritative journal and independent publication
	// check prove the sole missing settled fact is this operation's own fence.
	facts.RuntimeRestartPending = false
	facts.Settled = true
	return facts, nil
}

// A born successor's observation can expire while its actual Wait and birth
// remain owned. Never reclassify that expiry as a changed binding. Ordinary
// Ready keeps its historical binding projection; this purpose uses the same
// fresh binding check, command and schema validator without that broad wrapper.
func (c *Client) runtimeRestartReadiness(ctx context.Context) error {
	result, err := c.readyCommand(ctx)
	if err != nil {
		return err
	}
	return c.validateReadyResult(result)
}

func (scope *privateRuntimeRestartStart) waitReady(ctx context.Context, client *Client) error {
	if scope.record.Phase != restartstate.RuntimeRestartSuccessorAccepted || scope.record.NewPID == 0 {
		return protocol.ErrBinding
	}
	err := waitPrivateReadyWithProbe(ctx, client, client.options.ObservationTimeout, false, client.runtimeRestartReadiness)
	return restartfailure.Readiness(err)
}
