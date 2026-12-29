package client

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/control"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/maintenance"
	hostproc "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/process"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

// Snapshot is captured from an authenticated live host. It grants no authority
// to address a later generation or to choose a replacement executable.
type Snapshot struct {
	Active             bool                 `json:"active"`
	Epoch              string               `json:"epoch,omitempty"`
	Executable         string               `json:"executable,omitempty"`
	RetentionOlderThan string               `json:"retention_older_than,omitempty"`
	RetentionSource    hostretention.Source `json:"retention_source,omitempty"`
	PueueConfig        string               `json:"pueue_config,omitempty"`
}

func (q Query) InspectUpgrade(ctx context.Context) (Snapshot, error) {
	epoch, present, err := journal.ReadLatest(ctx, q.Store, q.Store.RootID())
	if err != nil || !present {
		return Snapshot{}, err
	}
	alive, err := hostproc.Present(epoch.Host)
	if err != nil {
		return Snapshot{}, err
	}
	if !alive {
		return Snapshot{Epoch: epoch.Epoch}, nil
	}
	if epoch.Kind == journal.Foreground {
		status, observeErr := observeForeground(ctx, q, epoch)
		if observeErr == nil && status.State == "foreground" {
			return Snapshot{}, errors.New("stop the foreground scheduler run before upgrading")
		}
		return Snapshot{}, observeErr
	}
	info, err := control.Contact(ctx, epoch, "upgrade-check")
	if err != nil || !info.Accepted {
		return Snapshot{}, errors.Join(errors.New("scheduler cannot pause safely; check scheduler status or stop it before upgrading"), err)
	}
	source, err := retentionSource(ctx, epoch, info.RetentionOlderThan)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Active: true, Epoch: epoch.Epoch, Executable: info.Executable, RetentionOlderThan: info.RetentionOlderThan, RetentionSource: source, PueueConfig: info.PueueConfig}, nil
}

// The age comes from the stable upgrade-check contract. Only a separate
// authenticated observation of this exact host may supply its source.
func retentionSource(ctx context.Context, epoch journal.Epoch, age string) (hostretention.Source, error) {
	status, err := control.RetentionStatus(ctx, epoch)
	if err != nil {
		return "", err
	}
	if status.State == hostretention.Unknown || status.OlderThan != age {
		return "", errors.Join(protocol.ErrIdentity, hostretention.ErrInvalid)
	}
	return status.Source, nil
}

// A matching age alone does not identify the same retention behavior.
// Validate the live participant again before requesting a state change.
func (s Snapshot) verifyRetention(ctx context.Context, epoch journal.Epoch) error {
	source, err := retentionSource(ctx, epoch, s.RetentionOlderThan)
	if err != nil {
		return err
	}
	if source != s.RetentionSource {
		return protocol.ErrIdentity
	}
	return nil
}

// Lost checks only exact process absence. The caller must also acquire both
// scheduler leases and repeat the observation before treating a loss as idle.
func (q Query) Lost(ctx context.Context, snapshot Snapshot) (bool, error) {
	if snapshot.Epoch == "" {
		return false, nil
	}
	epoch, present, err := journal.ReadLatestForStop(ctx, q.Store, q.Store.RootID())
	if err != nil || !present || epoch.Epoch != snapshot.Epoch {
		return false, errors.Join(protocol.ErrIdentity, err)
	}
	alive, err := hostproc.Present(epoch.Host)
	return !alive && err == nil, err
}

// PauseUpgrade waits for both the child and any retention run. A changed
// generation is never an invitation to stop its replacement.
func (q Query) PauseUpgrade(ctx context.Context, snapshot Snapshot) error {
	if !snapshot.Active {
		current, err := q.InspectUpgrade(ctx)
		if current.Active {
			return protocol.ErrIdentity
		}
		return err
	}
	epoch, present, err := journal.ReadLatestForStop(ctx, q.Store, q.Store.RootID())
	if err != nil || !present || epoch.Epoch != snapshot.Epoch || epoch.Kind != journal.Managed {
		return errors.Join(protocol.ErrIdentity, err)
	}
	if err = snapshot.verifyRetention(ctx, epoch); err != nil {
		return err
	}
	response, err := control.Contact(ctx, epoch, "upgrade-pause")
	if err != nil && response.Code == hostretention.PolicyWriteUnconfirmed {
		return err
	}
	if err != nil || !response.Accepted {
		return errors.Join(protocol.ErrPending, err)
	}
	failed, err := waitPaused(ctx, epoch)
	if failed {
		return maintenance.WriteFailure(nil)
	}
	return err
}

// A joined transfer failure blocks the pause, but is recoverable in place
// by the installation owner returning to the original executable.
func waitPaused(ctx context.Context, epoch journal.Epoch) (transferFailed bool, err error) {
	for {
		response, err := control.Contact(ctx, epoch, "status")
		if err != nil {
			return false, err
		}
		if response.Status.Fault || response.Status.StopAccepted {
			return false, protocol.ErrCleanupUnresolved
		}
		if response.Status.State == "pausing" && response.Status.Child == nil && response.Status.LastError == hostretention.PolicyWriteUnconfirmed {
			return true, nil
		}
		if response.Status.State == "paused" && response.Status.Child == nil {
			return false, nil
		}
		if err = waitPoll(ctx); err != nil {
			return false, err
		}
	}
}

// ShouldResume is used only to recover a previously live host after losing
// its process. A later host or an explicit stop supersedes that intent.
func (q Query) ShouldResume(ctx context.Context, snapshot Snapshot) (bool, error) {
	if !snapshot.Active {
		return false, nil
	}
	epoch, present, err := journal.ReadLatest(ctx, q.Store, q.Store.RootID())
	if err != nil || !present {
		return false, errors.Join(protocol.ErrIdentity, err)
	}
	if epoch.Kind != journal.Managed {
		return false, nil
	}
	if epoch.Epoch != snapshot.Epoch {
		replaces, checkErr := journal.Replaces(ctx, q.Store, epoch, q.Operation, snapshot.Epoch)
		if checkErr != nil || !replaces {
			return false, checkErr
		}
	}
	alive, err := hostproc.Present(epoch.Host)
	if err != nil || alive {
		return false, err
	}
	stopped, err := journal.StopRequested(ctx, q.Store, epoch)
	return !stopped && err == nil, err
}

func (q Query) ResumeUpgrade(ctx context.Context, snapshot Snapshot, executable string) (Snapshot, error) {
	if !snapshot.Active {
		return snapshot, nil
	}
	epoch, present, err := journal.ReadLatestForStop(ctx, q.Store, q.Store.RootID())
	if err != nil || !present || epoch.Kind != journal.Managed {
		return snapshot, errors.Join(protocol.ErrIdentity, err)
	}
	mode := observeReady
	if epoch.Epoch == snapshot.Epoch {
		stopped, stopErr := journal.StopRequested(ctx, q.Store, epoch)
		if stopped || stopErr != nil {
			return snapshot, stopErr
		}
		status, observeErr := control.Contact(ctx, epoch, "status")
		if observeErr != nil {
			return snapshot, observeErr
		}
		if status.Status.State == "pausing" || status.Status.State == "paused" {
			mode, err = q.resumePaused(ctx, snapshot, epoch, executable)
			if err != nil {
				return snapshot, err
			}
		}
	}
	return q.awaitReady(ctx, snapshot, executable, mode)
}

type readyMode uint8

const (
	observeReady readyMode = iota
	replaceHost
	returnToHost
)

func (q Query) resumePaused(ctx context.Context, s Snapshot, epoch journal.Epoch, executable string) (readyMode, error) {
	failed, err := waitPaused(ctx, epoch)
	if err != nil {
		return observeReady, err
	}
	if failed {
		if executable != s.Executable || s.RetentionSource == "" {
			return observeReady, protocol.ErrIdentity
		}
		if err = s.verifyInstallation(ctx, epoch, executable); err != nil {
			return observeReady, err
		}
		response, returnErr := control.Return(ctx, epoch, q.Operation)
		if returnErr != nil || !response.Accepted {
			return observeReady, errors.Join(protocol.ErrPending, returnErr)
		}
		return returnToHost, nil
	}
	if err = s.verifyRetention(ctx, epoch); err != nil {
		return observeReady, err
	}
	response, err := control.Contact(ctx, epoch, "upgrade-resume")
	if err != nil || !response.Accepted {
		return observeReady, errors.Join(protocol.ErrPending, err)
	}
	return replaceHost, nil
}

// AwaitReady checks the replacement's authenticated status. After a resume
// acknowledgement the old socket can close at any point, so only its durable
// stop marker is relevant until the next owner publishes a different epoch.
func (q Query) AwaitReady(ctx context.Context, snapshot Snapshot, executable string, replacing bool) (Snapshot, error) {
	mode := observeReady
	if replacing {
		mode = replaceHost
	}
	return q.awaitReady(ctx, snapshot, executable, mode)
}

func (q Query) awaitReady(ctx context.Context, snapshot Snapshot, executable string, mode readyMode) (Snapshot, error) {
	for {
		epoch, stopped, err := q.readUnstopped(ctx, snapshot, mode)
		if stopped || err != nil {
			return snapshot, err
		}
		ready, checkErr := q.replacementReady(ctx, epoch, executable, snapshot, mode)
		if checkErr != nil {
			return snapshot, checkErr
		}
		if ready {
			return q.confirmReady(ctx, epoch, snapshot, executable, mode == replaceHost)
		}
		if err = waitPoll(ctx); err != nil {
			return snapshot, err
		}
	}
}

// readUnstopped reads the latest epoch and whether its stop was requested.
func (q Query) readUnstopped(ctx context.Context, snapshot Snapshot, mode readyMode) (journal.Epoch, bool, error) {
	epoch, present, err := journal.ReadLatest(ctx, q.Store, q.Store.RootID())
	if err != nil && ctx.Err() != nil {
		return epoch, false, waitExpired(ctx, err)
	}
	if err != nil || !present || epoch.Kind != journal.Managed {
		return epoch, false, errors.Join(protocol.ErrIdentity, err)
	}
	if mode == returnToHost && epoch.Epoch != snapshot.Epoch {
		return epoch, false, protocol.ErrIdentity
	}
	stopped, err := journal.StopRequested(ctx, q.Store, epoch)
	if err != nil && ctx.Err() != nil {
		return epoch, false, waitExpired(ctx, err)
	}
	return epoch, stopped, err
}

func (q Query) confirmReady(ctx context.Context, epoch journal.Epoch, snapshot Snapshot, executable string, replacing bool) (Snapshot, error) {
	if q.Operation != "" {
		owned, err := journal.Replaces(ctx, q.Store, epoch, q.Operation, snapshot.Epoch)
		if err != nil {
			return snapshot, err
		}
		if replacing && !owned {
			return snapshot, protocol.ErrIdentity
		}
		replacing = owned
	}
	if replacing {
		snapshot.Epoch, snapshot.Executable = epoch.Epoch, executable
	}
	return snapshot, nil
}

func (q Query) replacementReady(ctx context.Context, epoch journal.Epoch, executable string, expected Snapshot, mode readyMode) (bool, error) {
	if mode == replaceHost && epoch.Epoch == expected.Epoch {
		return false, nil
	}
	status, err := Observe(ctx, q)
	if err != nil {
		return false, err
	}
	if status.Fault {
		return false, protocol.ErrIncompatible
	}
	if !status.Ready || status.Epoch != epoch.Epoch {
		return false, nil
	}
	if err = expected.verifyInstallation(ctx, epoch, executable); err != nil {
		return false, err
	}
	return true, nil
}

func (expected Snapshot) verifyInstallation(ctx context.Context, epoch journal.Epoch, executable string) error {
	info, err := control.Contact(ctx, epoch, "upgrade-check")
	if err != nil || !info.Accepted || info.Executable != executable || info.PueueConfig != expected.PueueConfig || info.RetentionOlderThan != expected.RetentionOlderThan {
		return errors.Join(protocol.ErrIdentity, err)
	}
	source, err := retentionSource(ctx, epoch, info.RetentionOlderThan)
	if err != nil {
		return err
	}
	if expected.RetentionSource != "" && expected.RetentionSource != source || expected.RetentionSource == "" && source == hostretention.Saved {
		return protocol.ErrIdentity
	}
	return nil
}

func waitPoll(ctx context.Context) error {
	timer := time.NewTimer(50 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return waitExpired(ctx, nil)
	case <-timer.C:
		return nil
	}
}

// waitExpired reports a wait that its caller ended. A read cut short by that
// end proves nothing about the replacement.
func waitExpired(ctx context.Context, readErr error) error {
	return errors.Join(protocol.ErrPending, ctx.Err(), readErr)
}
