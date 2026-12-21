package nativecli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/availability"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/daemonpid"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/daemonstop"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/pending"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	ownershutdown "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func (f *Fixture) cleanup(ctx context.Context) (resultErr error) {
	defer func() { resultErr = errors.Join(resultErr, f.closePins()) }()
	if f.closeTasks != nil {
		if err := f.requireDeletionIdentity(); err != nil {
			return f.cleanupSubjectError(err)
		}
		if err := f.closeTasks(ctx); err != nil {
			return f.cleanupSubjectError(errors.Join(err, f.trackCleanupOwner(ctx)))
		}
	}
	if f.started {
		if err := f.closeRuntime(ctx); err != nil {
			return err
		}
	}
	if err := f.requireDeletionIdentity(); err != nil {
		return err
	}
	if err := f.closePins(); err != nil {
		return err // A descriptor cleanup fault cannot authorize path deletion.
	}
	if f.base == "" {
		return nil
	}
	if err := os.RemoveAll(f.base); err != nil {
		return err
	}
	if _, err := os.Lstat(f.base); !errors.Is(err, os.ErrNotExist) {
		return errors.Join(errors.New("owned CLI directory deletion unverified"), err)
	}
	return nil
}

func (f *Fixture) requireDeletionIdentity() error {
	if f.base != "" && f.basePin == nil {
		return errors.New("owned CLI base identity was not recorded")
	}
	for _, held := range []struct {
		path string
		pin  *os.File
	}{{f.root, f.rootPin}, {f.base, f.basePin}} {
		if err := requireRuntimeRestartCLIDirectory(held.path, held.pin); err != nil {
			return err
		}
	}
	if f.base == "" {
		return nil
	}
	parent, err := os.Lstat(filepath.Dir(f.base))
	if err != nil || f.parentInfo == nil || !os.SameFile(f.parentInfo, parent) {
		return errors.Join(errors.New("owned CLI parent identity changed or was not recorded"), err)
	}
	return nil
}

func requireRuntimeRestartCLIDirectory(path string, pin *os.File) error {
	if pin == nil {
		if path == "" {
			return nil
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return nil // No child directory was created before setup failed.
		} else if err != nil {
			return err
		}
		return errors.New("owned CLI directory identity was not recorded")
	}
	info, err := pin.Stat()
	visible, statErr := os.Lstat(path)
	if err != nil || statErr != nil {
		return errors.Join(err, statErr)
	}
	if !visible.IsDir() || visible.Mode()&os.ModeSymlink != 0 || !os.SameFile(info, visible) {
		return errors.New("owned CLI directory identity changed")
	}
	return nil
}

func (f *Fixture) closePins() (resultErr error) {
	for _, pin := range []**os.File{&f.rootPin, &f.basePin} {
		if *pin != nil {
			resultErr = errors.Join(resultErr, (*pin).Close())
			*pin = nil
		}
	}
	return resultErr
}

func (f *Fixture) closeRuntime(ctx context.Context) (resultErr error) {
	if err := f.requireDeletionIdentity(); err != nil {
		return err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = f.cleanupSubjectError(errors.Join(resultErr, reader.Close())) }()
	if f.rootID == "" || reader.RootID() != f.rootID || reader.Root() != f.root {
		return infraorigin.ErrIdentity
	}
	if err = requireRuntimeRestartCLIDirectory(f.root, f.rootPin); err != nil {
		return err
	}
	refreshErr := f.ensureCleanupStartup(ctx, reader)

	if err = f.CloseObservedDaemon(ctx); err != nil {
		// Even a genuinely unknown daemon must not hide a newly elected owner.
		// The cooperative owner boundary decides whether serving can close.
		return errors.Join(err, refreshErr, f.stopCleanupOwner(ctx, reader))
	}

	// No infrastructure RPC or resident wait occurs while bootstrap EX is held.
	if err = f.stopCleanupOwner(ctx, reader); err != nil {
		return errors.Join(err, refreshErr)
	}
	if err = f.waitCleanupOwners(ctx, reader); err != nil {
		return err
	}
	if refreshErr != nil && !availability.Only(refreshErr) {
		return refreshErr
	}
	return nil
}

func (f *Fixture) waitCleanupOwners(ctx context.Context, reader *taskdir.ReadOnlyStore) error {
	for _, startup := range f.startups {
		closed, closeErr := ownerstatus.WaitOwnerProcessClosed(ctx, reader, startup)
		if closeErr != nil || closed.ProcessClosure != ownerstatus.OwnerProcessClosed {
			return errors.Join(errors.New("owned resident process closure unverified"), closeErr)
		}
		if startup == f.startups[0] {
			if err := f.verifyOriginalOwner(closed); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *Fixture) trackCleanupOwner(ctx context.Context) (resultErr error) {
	if !f.started {
		return nil
	}
	if err := f.requireDeletionIdentity(); err != nil {
		return err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	return f.ensureCleanupStartup(ctx, reader)
}

func (f *Fixture) stopCleanupOwner(ctx context.Context, reader *taskdir.ReadOnlyStore) error {
	stopped, stopErr := ownershutdown.StopOwnerServing(ctx, reader)
	if stopped.Startup != (infrastartup.StartupReference{}) {
		if err := f.rememberCleanupOwner(stopped.Startup, stopped.Process); err != nil {
			return errors.Join(stopErr, err)
		}
	}
	if stopErr != nil || stopped.State != ownerstatus.OwnerServingReleased {
		return errors.Join(errors.New("owned resident serving release unverified"), stopErr)
	}
	return nil
}

func (f *Fixture) rememberCleanupOwner(startup infrastartup.StartupReference, process infrastartup.ProcessIdentity) error {
	reference, err := process.Reference()
	if err != nil {
		return err
	}
	token, err := infrarestart.FormatRuntimeRestartReference(infrarestart.RuntimeRestartReference{RootID: f.rootID, Startup: startup})
	if err != nil {
		return err
	}
	if err = f.rememberStartup(token); err != nil {
		return err
	}
	f.cleanupOwner, f.cleanupProcess = startup, reference
	return nil
}

func (f *Fixture) cleanupSubjectError(cause error) error {
	if cause == nil {
		return nil
	}
	return fmt.Errorf("retained CLI cleanup owner=%+v pid=%d start=%q known_startups=%+v: %w", f.cleanupOwner, f.cleanupProcess.PID(), f.cleanupProcess.StartToken(), f.startups, cause)
}

func (f *Fixture) ensureCleanupStartup(ctx context.Context, reader *taskdir.ReadOnlyStore) error {
	if reader == nil {
		return os.ErrInvalid
	}
	if f.rootID == "" || reader.RootID() != f.rootID || reader.Root() != f.root {
		return infraorigin.ErrIdentity
	}
	if err := requireRuntimeRestartCLIDirectory(f.root, f.rootPin); err != nil {
		return err
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	observed, process, err := observeRuntimeRestartCLICleanupOwner(probe, reader)
	if err != nil {
		return err
	}
	token, err := infrarestart.FormatRuntimeRestartReference(infrarestart.RuntimeRestartReference{RootID: f.rootID, Startup: observed})
	if err != nil {
		return err
	}
	if err = f.rememberStartup(token); err != nil {
		return err
	}
	if f.originalOwner == (processidentity.ProcessRef{}) {
		f.originalOwner = process
	}
	f.cleanupOwner, f.cleanupProcess = observed, process
	return nil
}

func observeRuntimeRestartCLICleanupOwner(ctx context.Context, reader *taskdir.ReadOnlyStore) (infrastartup.StartupReference, processidentity.ProcessRef, error) {
	observed, err := infraclient.ProbeOwner(ctx, reader)
	if err != nil {
		return infrastartup.StartupReference{}, processidentity.ProcessRef{}, err
	}
	selected, err := ownerstatus.ObserveOwnerProcessClosed(ctx, reader, observed)
	if err != nil || selected.ProcessClosure != ownerstatus.OwnerProcessPending {
		return infrastartup.StartupReference{}, processidentity.ProcessRef{}, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	process, err := selected.Process.Reference()
	if err != nil {
		return infrastartup.StartupReference{}, processidentity.ProcessRef{}, err
	}
	current, err := infraclient.ProbeOwner(ctx, reader)
	if err != nil || current != observed {
		return infrastartup.StartupReference{}, processidentity.ProcessRef{}, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return observed, process, nil
}

func (f *Fixture) verifyOriginalOwner(closed ownerstatus.OwnerStopResult) error {
	process, err := closed.Process.Reference()
	if err != nil {
		return err
	}
	same, err := processidentity.SameProcess(process, f.originalOwner)
	if err != nil || !same {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return nil
}

func (f *Fixture) CloseObservedDaemon(ctx context.Context) error {
	pending, err := restartview.Pending(ctx, f.root)
	if err != nil {
		return err
	}
	if pending {
		return pueue.WithExistingBootstrapLockContext(ctx, f.root, f.closePendingDaemon)
	}
	target, err := pueue.ObservePrivateExecutionTarget(ctx, f.root, pueue.Options{Environment: f.environment})
	if err != nil {
		return err // Pending/unknown birth is retained, never adopted for cleanup.
	}
	if target.State() == pueue.ExecutionTargetRunning {
		if err = f.shutdownDaemon(ctx, target); err != nil {
			return err
		}
	} else if target.State() != pueue.ExecutionTargetAbsent {
		return pueue.ErrExecutionTargetUnverified
	}
	return nil
}

func (f *Fixture) closePendingDaemon(ctx context.Context) error {
	if err := f.requireDeletionIdentity(); err != nil {
		return err
	}
	receipt, err := pending.Read(ctx, f.root, f.rootID, f.startups)
	if err != nil {
		return err
	}
	reference, err := receipt.ActiveBirth()
	if err != nil {
		return err
	}
	if err = receipt.RequireHistoricalAbsence(ctx); err != nil {
		return err
	}
	options := pueue.Options{Environment: f.environment, ControlOwnerExecutable: filepath.Join(f.bin, "delegate-run"), WaitForPendingClose: true}
	client, err := pueue.BindSaved(ctx, receipt.Binding, options)
	if err != nil {
		if client != nil {
			err = errors.Join(err, client.CloseAfterPending(err))
		}
		return err
	}
	if err = daemonpid.Require(f.root, receipt.Binding, reference); err != nil {
		return errors.Join(err, client.CloseAfterPending(err))
	}
	closeErr := daemonstop.Known(ctx, client, reference)
	return errors.Join(closeErr, client.CloseAfterPending(closeErr))
}

func (f *Fixture) shutdownDaemon(ctx context.Context, target pueue.ExecutionTarget) error {
	reference, err := processidentity.NewProcessRef(target.PID(), target.StartToken())
	if err != nil {
		return err
	}
	options := pueue.Options{Environment: f.environment, ControlOwnerExecutable: filepath.Join(f.bin, "delegate-run"), WaitForPendingClose: true}
	err = pueue.WithExistingBootstrapLockContext(ctx, f.root, func(locked context.Context) error {
		if identityErr := f.requireDeletionIdentity(); identityErr != nil {
			return identityErr
		}
		client, found, prepareErr := pueue.PreparePublishedPrivateWithLock(locked, f.root, options)
		if prepareErr != nil || !found || client == nil {
			if client != nil {
				prepareErr = errors.Join(prepareErr, client.CloseAfterPending(prepareErr))
			}
			return errors.Join(errors.New("owned published daemon client unavailable"), prepareErr)
		}
		shutdownErr := daemonstop.Published(locked, client)
		return errors.Join(shutdownErr, client.CloseAfterPending(shutdownErr))
	})
	if err != nil {
		return err
	}
	return processwatch.WaitProcessAbsent(ctx, reference)
}
