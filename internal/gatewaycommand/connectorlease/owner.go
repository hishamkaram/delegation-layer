// Package connectorlease distinguishes a Delegate connector from transient
// SDK credential readers. Only a connector can publish a live owner.
package connectorlease

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

type owner struct {
	sdk.Runtime
	lease *filelease.LockFile
}

func open(ctx context.Context, profile string) (*filelease.LockFile, error) {
	return filelease.OpenLockFileContext(ctx, filepath.Join(profile, ".delegate-connector.lock"), filelease.LockLevelNone)
}

// Claim runs under the profile startup lock after successful SDK acquisition.
// The caller owns exactly one Close on the returned runtime, including errors.
func Claim(ctx context.Context, profile string, runtime sdk.Runtime) (sdk.Runtime, error) {
	lock, err := open(ctx, profile)
	if err != nil {
		return runtime, err
	}
	if err = lock.LockEX(ctx); err != nil {
		return runtime, errors.Join(err, lock.Close())
	}
	return &owner{Runtime: runtime, lease: lock}, nil
}

func (o *owner) Close() error {
	// Do not attribute a subsequent credential reader to this connector.
	releaseErr := o.lease.Close()
	return errors.Join(releaseErr, o.Runtime.Close())
}

// Handoff requires positive runtime proof for both manual and managed
// recovery. Ordinary SDK consumers retain their identity-only semantics.
type Handoff struct{ sdk.Installed }

func (c Handoff) RuntimeInactive(ctx context.Context, profile string) (idle bool, result error) {
	// Expiry can occur inside either probe as well as between probes.
	// Retain concrete causes alongside the outstanding handoff.
	defer func() {
		if result != nil && ctx.Err() != nil && errors.Is(result, ctx.Err()) {
			result = errors.Join(servicefault.ErrPending, result)
		}
	}()
	for {
		idle, err := c.Installed.RuntimeInactive(ctx, profile)
		if err != nil || idle {
			return idle, err
		}
		held, err := Held(ctx, profile)
		if err != nil || held {
			return false, err
		}
		// An inspection, a closing runtime or an older connector could own
		// the identity. Wait within the caller's budget. Never infer a start.
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Held checks for a published connector without borrowing the SDK identity.
func Held(ctx context.Context, profile string) (bool, error) {
	probe, err := open(ctx, profile)
	if err != nil {
		return false, err
	}
	// Shared probes cannot mistake another observer for a live connector.
	err = probe.LockSHNonblockingContext(ctx)
	if prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrLockBusy) }) {
		return true, probe.Close()
	}
	return false, errors.Join(err, probe.Close())
}
