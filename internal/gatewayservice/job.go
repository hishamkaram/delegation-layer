package gatewayservice

// The GUI invocation adapter shares Manager's private profile coordination,
// validated service configuration and launchd primitives; it stays owner-local.

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/launchplist"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/liveness"

	sourceconflict "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
	guitarget "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/target"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/guijournal"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/deadline"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/launchjob"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"

	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
	"golang.org/x/sys/unix"
)

type GUIUpgradeControl interface {
	RunGUIUpgrade(context.Context, guiupgrade.Request) (guiupgrade.Result, error)
	ClaimGUIUpgrade(context.Context, guiupgrade.Request) (*GUIUpgradeClaim, error)
}

// RunGUIUpgrade owns one profile control slot. All profile coordination ends
// before launch or waiting: the GUI child needs those same owner locks.
func (m *Manager) RunGUIUpgrade(ctx context.Context, request guiupgrade.Request) (guiupgrade.Result, error) {
	return m.runGUIUpgrade(ctx, request.Profile, func() (guiupgrade.Request, bool, error) { return m.prepareGUIUpgrade(ctx, request) })
}

func (m *Manager) runGUIUpgrade(ctx context.Context, profile string, prepare func() (guiupgrade.Request, bool, error)) (guiupgrade.Result, error) {
	if err := deadline.Require(ctx); err != nil {
		return guiupgrade.Result{}, err
	}
	if m.config.Platform != servicedef.MacOS || profile != m.config.ProfileDirectory {
		return guiupgrade.Result{}, servicedef.ErrConfiguration
	}
	if err := m.gui(ctx); err != nil {
		return guiupgrade.Result{}, err
	}
	var selected guiupgrade.Request
	var launch bool
	err := m.WithProfileLock(ctx, func() error {
		var err error
		selected, launch, err = prepare()
		return err
	})
	if err != nil {
		return guiupgrade.Result{}, err
	}
	if launch {
		if err = m.bootstrapGUIUpgrade(ctx, selected); err != nil {
			return guiupgrade.Result{}, errors.Join(guiupgrade.ErrUnknown, err)
		}
	}
	return m.observeGUIUpgrade(ctx, selected)
}

func (m *Manager) prepareGUIUpgrade(ctx context.Context, requested guiupgrade.Request) (guiupgrade.Request, bool, error) {
	if err := ctx.Err(); err != nil {
		return requested, false, err
	}
	previous, found, err := m.slot.Active()
	if err != nil {
		return requested, false, err
	}
	if found {
		return m.reconcileGUIUpgrade(ctx, requested, previous)
	}
	path, present, err := m.runtimePATHLocked()
	if err != nil {
		return requested, false, err
	}
	requested.SelectRuntimePATH(m.config.Path, path, present)
	return m.publishGUIUpgrade(ctx, requested, "")
}

func (m *Manager) reconcileGUIUpgrade(ctx context.Context, requested, previous guiupgrade.Request) (guiupgrade.Request, bool, error) {
	if err := requested.CheckRetainedScope(previous); err != nil {
		return previous, false, err
	}
	result, found, err := m.slot.Result(previous)
	if err != nil {
		return previous, false, err
	}
	if found {
		if _, proof, proofErr := m.slot.NotStarted(previous); proofErr != nil || proof {
			return previous, false, errors.Join(guiupgrade.ErrRecord, proofErr)
		}
		return m.reconcileGUIResult(ctx, requested, previous, result)
	}
	if _, found, err = m.slot.NotStarted(previous); err != nil {
		return previous, false, err
	} else if found {
		return m.reconcileGUINotStarted(ctx, requested, previous)
	}
	if requested.Executable != previous.Executable {
		return previous, false, sourceconflict.NewSourceConflict(sourceconflict.ConflictRetainedTarget, sourceconflict.ConflictSelectedExecutableChanged)
	}
	attempted, err := m.slot.Marker(previous, "attempted")
	if err != nil || attempted {
		return previous, false, err
	}
	// No attempted marker: this staging invocation was never launchable.
	requested.RetainStagedIntent(previous)
	requested.UsePriorPATH(previous)
	return m.publishGUIUpgrade(ctx, requested, previous.Invocation)
}

func (m *Manager) reconcileGUINotStarted(ctx context.Context, requested, previous guiupgrade.Request) (guiupgrade.Request, bool, error) {
	cleaned, err := m.slot.Marker(previous, "cleaned")
	if err != nil || !cleaned {
		return previous, false, err
	}
	if err = m.slot.ValidateReleasedNoClaim(previous); err != nil {
		return previous, false, err
	}
	if err = requested.RetainNoStartIntent(previous); err != nil {
		return previous, false, err
	}
	requested.UsePriorPATH(previous)
	return m.publishGUIUpgrade(ctx, requested, previous.Invocation)
}

func (m *Manager) reconcileGUIResult(ctx context.Context, requested, previous guiupgrade.Request, result guiupgrade.Result) (guiupgrade.Request, bool, error) {
	cleaned, err := m.slot.Marker(previous, "cleaned")
	if err != nil || !cleaned {
		return previous, false, err
	}
	if result.ExitCode == 0 && !result.Pending {
		return m.reconcileCompletedGUIUpgrade(ctx, requested, previous)
	}
	if err = requested.RetainRetryIntent(previous, result); err != nil {
		return previous, false, err
	}
	requested.UsePriorPATH(previous)
	return m.publishGUIUpgrade(ctx, requested, previous.Invocation)
}

func (m *Manager) reconcileCompletedGUIUpgrade(ctx context.Context, requested, previous guiupgrade.Request) (guiupgrade.Request, bool, error) {
	if requested.SavedSource.Executable != previous.Executable {
		return previous, false, sourceconflict.NewSourceConflict(sourceconflict.ConflictCompletedSource, sourceconflict.ConflictSavedSourceChanged)
	}
	if requested.Executable == previous.Executable {
		return previous, false, nil
	}
	path, present, err := m.runtimePATHLocked()
	if err != nil {
		return previous, false, err
	}
	requested.SelectRuntimePATH(m.config.Path, path, present)
	return m.publishGUIUpgrade(ctx, requested, previous.Invocation)
}

func (m *Manager) publishGUIUpgrade(ctx context.Context, request guiupgrade.Request, previous string) (guiupgrade.Request, bool, error) {
	invocation, err := guijournal.RandomID()
	if err != nil {
		return request, false, err
	}
	request.Version, request.Invocation = 1, invocation
	if deadline, ok := ctx.Deadline(); ok {
		request.Deadline = deadline.UTC()
	}
	if err := request.Validate(); err != nil {
		return request, false, err
	}
	path, lookupErr := verifiedexec.LocatePath(request.Executable)
	if lookupErr != nil {
		return request, false, guitarget.NewTargetError(guitarget.TargetUnavailable, lookupErr)
	}
	if path != request.Executable {
		return request, false, guitarget.NewTargetError(guitarget.TargetChanged, nil)
	}
	if err := m.slot.Stage(request); err != nil {
		return request, false, err
	}
	// Publication precedes retirement of the old pending seed. Under the
	// profile lock, no attempted marker can exist without an active reference.
	if err := m.slot.PublishActive(request); err != nil {
		return request, false, err
	}
	if previous != "" {
		if err := m.slot.Remove(previous); err != nil {
			return request, false, err
		}
	}
	if err := ctx.Err(); err != nil {
		return request, false, err
	}
	if err := m.slot.WriteMarker(request, "attempted"); err != nil {
		return request, false, err
	}
	return request, true, nil
}

func (m *Manager) runtimePATHLocked() (string, bool, error) {
	data, found, err := m.readUnitDefinition()
	if err != nil || !found {
		return "", found, err
	}
	path, err := servicedef.InstalledPath(m.config.Platform, data)
	return path, true, err
}

func (m *Manager) guiUpgradeTarget(request guiupgrade.Request) string {
	return m.guiDomain() + "/" + launchplist.Label(m.name, request)
}

func (m *Manager) bootstrapGUIUpgrade(ctx context.Context, request guiupgrade.Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data := launchplist.Render(m.name, m.slot.File(request, "request.json"), request)
	path := m.slot.File(request, "job.plist")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	err = errors.Join(writeErr, diskbarrier.BarrierFile(file), file.Close(), guijournal.Barrier(m.slot.Record(request.Invocation)))
	if err != nil {
		return err
	}
	return m.requireCommand(ctx, "bootstrap", m.guiDomain(), path)
}

func (m *Manager) observeGUIUpgrade(ctx context.Context, request guiupgrade.Request) (guiupgrade.Result, error) {
	delay := 25 * time.Millisecond
	for {
		result, err := m.observeGUIUpgradeStep(ctx, request)
		if err == nil || !servicefault.IsPending(err) {
			return result, err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return result, errors.Join(guiupgrade.ErrUnknown, ctx.Err())
		case <-timer.C:
			delay = min(2*delay, time.Second)
		}
	}
}

func (m *Manager) observeGUIUpgradeStep(ctx context.Context, request guiupgrade.Request) (guiupgrade.Result, error) {
	result, found, err := m.slot.Result(request)
	if err != nil {
		return result, err
	}
	if found {
		if _, proof, proofErr := m.slot.NotStarted(request); proofErr != nil || proof {
			return result, errors.Join(guiupgrade.ErrRecord, proofErr)
		}
		return result, m.finishGUIObservation(ctx, request, result)
	}
	if proof, found, proofErr := m.slot.NotStarted(request); proofErr != nil {
		return result, proofErr
	} else if found {
		return result, m.finishGUINotStarted(ctx, request, proof)
	}
	return m.observeGUIWithoutResult(ctx, request)
}

func (m *Manager) observeGUIWithoutResult(ctx context.Context, request guiupgrade.Request) (guiupgrade.Result, error) {
	observed, readErr := m.invoke(ctx, "print", m.guiUpgradeTarget(request))
	readErr = guiManagerObservationError(observed, readErr)
	if readErr != nil {
		return guiupgrade.Result{}, errors.Join(guiupgrade.ErrUnknown, readErr)
	}
	if observed.ExitCode != 0 {
		// A concurrent observer may have joined and removed the exact job.
		outcome, err := m.slot.Committed(request)
		if err == nil && (outcome.HasResult || outcome.HasProof) {
			return outcome.Result, servicefault.ErrPending
		}
		return outcome.Result, errors.Join(guiupgrade.ErrUnknown, err)
	}
	state := launchjob.Parse(observed.Stdout)
	if !state.Exited() {
		return guiupgrade.Result{}, servicefault.ErrPending
	}
	proof := guiupgrade.NotStartedProof{Invocation: request.Invocation, ExitCode: *state.Exit}
	if err := m.recordGUINotStarted(ctx, request, proof); err != nil {
		return guiupgrade.Result{}, err
	}
	return guiupgrade.Result{}, m.finishGUINotStarted(ctx, request, proof)
}

func (m *Manager) recordGUINotStarted(ctx context.Context, request guiupgrade.Request, proof guiupgrade.NotStartedProof) error {
	return m.WithProfileLock(ctx, func() error {
		if err := m.slot.ValidateActive(request); err != nil {
			return err
		}
		outcome, err := m.slot.Committed(request)
		if err != nil {
			return err
		}
		if outcome.HasResult {
			return servicefault.ErrPending
		}
		if outcome.HasProof {
			if outcome.Proof != proof {
				return guiupgrade.ErrRecord
			}
			return nil
		}
		if err = m.slot.ValidateNoClaim(request); err != nil {
			return err
		}
		if err = proof.Validate(request); err != nil {
			return err
		}
		return m.slot.PublishNotStarted(request, proof)
	})
}

func (m *Manager) finishGUINotStarted(ctx context.Context, request guiupgrade.Request, proof guiupgrade.NotStartedProof) error {
	if err := m.slot.ValidateNoClaim(request); err != nil {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	released, err := liveness.Released(m.slot.File(request, "alive"))
	if err != nil || !released {
		return errors.Join(servicefault.ErrPending, err)
	}
	cleaned, err := m.slot.Marker(request, "cleaned")
	if err == nil && !cleaned {
		err = m.cleanupGUIJob(ctx, request)
	}
	return errors.Join(&guiupgrade.NotStartedError{ExitCode: proof.ExitCode}, err)
}

func (m *Manager) finishGUIObservation(ctx context.Context, request guiupgrade.Request, result guiupgrade.Result) error {
	cleaned, err := m.slot.Marker(request, "cleaned")
	if err != nil || cleaned {
		return err
	}
	closed, err := liveness.Released(m.slot.File(request, "alive"))
	if err != nil || !closed {
		return errors.Join(servicefault.ErrPending, err)
	}
	if err = m.joinGUIUpgrade(ctx, request, result); err != nil {
		return err
	}
	return m.cleanupGUIJob(ctx, request)
}

func (m *Manager) joinGUIUpgrade(ctx context.Context, request guiupgrade.Request, result guiupgrade.Result) error {
	joined, err := m.slot.Marker(request, "joined")
	if err != nil || joined {
		return err
	}
	observed, readErr := m.invoke(ctx, "print", m.guiUpgradeTarget(request))
	readErr = guiManagerObservationError(observed, readErr)
	if readErr != nil || observed.ExitCode != 0 {
		return m.concurrentGUIJoin(request, observed, readErr)
	}
	state := launchjob.Parse(observed.Stdout)
	if !state.Exited() {
		return servicefault.ErrPending
	}
	if *state.Exit != result.ExitCode {
		return guiupgrade.ErrUnknown
	}
	return m.slot.WriteMarker(request, "joined")
}

func (m *Manager) concurrentGUIJoin(request guiupgrade.Request, observed Result, readErr error) error {
	if readErr == nil && observed.ExitCode == 113 {
		joined, err := m.slot.Marker(request, "joined")
		if err == nil && joined {
			return nil
		}
		readErr = errors.Join(readErr, err)
	}
	return errors.Join(guiupgrade.ErrUnknown, readErr)
}

func guiManagerObservationError(observed Result, err error) error {
	if observed.ExitCode != 0 && observed.ExitCode != 113 {
		return errors.Join(servicefault.ErrManager, err)
	}
	return err
}

func (m *Manager) cleanupGUIJob(ctx context.Context, request guiupgrade.Request) error {
	code, err := m.probe(ctx, "print", m.guiUpgradeTarget(request))
	if err != nil {
		return err
	}
	if code == 0 {
		observed, bootoutErr := m.invoke(ctx, "bootout", m.guiUpgradeTarget(request))
		if bootoutErr != nil {
			return bootoutErr
		}
		if observed.ExitCode != 0 && observed.ExitCode != 113 {
			return servicefault.ErrManager
		}
	} else if code != 113 {
		return servicefault.ErrManager
	}
	code, err = m.probe(ctx, "print", m.guiUpgradeTarget(request))
	if err != nil || code != 113 {
		return errors.Join(servicefault.ErrManager, err)
	}
	if err = m.gui(ctx); err != nil {
		return err
	}
	return m.slot.WriteMarker(request, "cleaned")
}

// GUIUpgradeClaim owns the child's alive lock through terminal publication.
// Duplicate claims are refused before SDK, service or Native mutation.
type GUIUpgradeClaim struct {
	request guiupgrade.Request
	manager *Manager
	alive   *liveness.Lease
}

func (m *Manager) validateGUIClaim(ctx context.Context, request guiupgrade.Request) error {
	if err := deadline.Require(ctx); err != nil {
		return err
	}
	if err := request.Validate(); err != nil || request.Profile != m.config.ProfileDirectory || !request.Deadline.After(time.Now()) {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	// This supplementary lookup precedes the atomic profile-coordinated fence.
	state, err := m.invoke(ctx, "print", m.guiUpgradeTarget(request))
	if err != nil || state.ExitCode != 0 || launchjob.Parse(state.Stdout).PID != os.Getpid() {
		return errors.Join(servicefault.ErrGUIRequired, err)
	}
	return nil
}

func (m *Manager) ClaimGUIUpgrade(ctx context.Context, request guiupgrade.Request) (*GUIUpgradeClaim, error) {
	if err := m.validateGUIClaim(ctx, request); err != nil {
		return nil, err
	}
	var claim *GUIUpgradeClaim
	err := m.WithProfileLock(ctx, func() error {
		if err := m.slot.ValidateActive(request); err != nil {
			return err
		}
		if !request.Deadline.After(time.Now()) {
			return guiupgrade.ErrRecord
		}
		if _, found, err := m.slot.NotStarted(request); err != nil || found {
			return errors.Join(guiupgrade.ErrRecord, err)
		}
		var err error
		claim, err = m.publishGUIClaim(request)
		return err
	})
	if err != nil && claim != nil {
		return nil, errors.Join(err, claim.alive.Release())
	}
	return claim, err
}

func (m *Manager) publishGUIClaim(request guiupgrade.Request) (*GUIUpgradeClaim, error) {
	alive, err := liveness.Claim(m.slot.File(request, "alive"))
	if err != nil {
		return nil, err
	}
	if err = m.slot.CreateMarker(request, "claim"); err != nil {
		return nil, errors.Join(err, alive.Release())
	}
	return &GUIUpgradeClaim{request: request, manager: m, alive: alive}, nil
}

func (c *GUIUpgradeClaim) Finish(result guiupgrade.Result) error {
	if c == nil || c.alive == nil {
		return guiupgrade.ErrRecord
	}
	lease := c.alive
	c.alive = nil
	validation := result.Validate(c.request)
	var writeErr error
	if validation == nil {
		writeErr = guijournal.WriteJSON(c.manager.slot.File(c.request, "result.json"), result)
	}
	return errors.Join(validation, writeErr, lease.Release())
}
