package pueue

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restorearchive"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restorestream"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// PrivateRestoreSource exposes the observed source identity without archive access.
type PrivateRestoreSource = restorearchive.Source

type PrivateRestorePresence uint8

const (
	PrivateRestoreMissing PrivateRestorePresence = iota + 1
	PrivateRestorePresent
)

// PrivateRestoreObservation is a read-only snapshot. Pueue owns the source
// bytes; callers own closure policy and must not infer safety from absence.
type PrivateRestoreObservation struct {
	presence PrivateRestorePresence
	source   PrivateRestoreSource
	snapshot queuestatus.QueueSnapshot
}

func (o PrivateRestoreObservation) Presence() PrivateRestorePresence { return o.presence }
func (o PrivateRestoreObservation) Source() PrivateRestoreSource     { return o.source }
func (o PrivateRestoreObservation) Snapshot() queuestatus.QueueSnapshot {
	return queuestatus.CloneQueueSnapshot(o.snapshot)
}

// ObservePrivateRestore reads only the config-selected native state for the
// exact published generation. It takes no locks and creates or repairs nothing.
func ObservePrivateRestore(ctx context.Context, root taskdir.RootPin, expectedGeneration supervisorref.SupervisorRef, resolution pathcontext.Context) (observation PrivateRestoreObservation, resultErr error) {
	if ctx == nil {
		return observation, os.ErrInvalid
	}
	if err := checkPrivateRestoreGeneration(ctx, root, expectedGeneration); err != nil {
		return observation, err
	}
	selected, err := privateRestoreResolution(expectedGeneration, resolution)
	if err != nil {
		return observation, err
	}
	files, err := restorearchive.Open(ctx, root, expectedGeneration, selected)
	defer func() {
		resultErr = errors.Join(resultErr, files.Close())
		if resultErr != nil {
			observation = PrivateRestoreObservation{}
		}
	}()
	if err != nil {
		return observation, restorestream.Fault(protocol.ErrPrivateRestoreLayout, err)
	}
	var present bool
	observation.snapshot, observation.source, present, err = files.Read(ctx, expectedGeneration.ObservedVersion)
	if err != nil {
		return observation, err
	}
	observation.presence = PrivateRestoreMissing
	if present {
		observation.presence = PrivateRestorePresent
	}
	if err = files.Revalidate(ctx); err != nil {
		return observation, restorestream.Fault(protocol.ErrPrivateRestoreLayout, err)
	}
	if err = checkPrivateRestoreGeneration(ctx, root, expectedGeneration); err != nil {
		return observation, err
	}
	return observation, nil
}

func checkPrivateRestoreGeneration(ctx context.Context, root taskdir.RootPin, expected supervisorref.SupervisorRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pin, err := controlpin.Read(ctx, root.Root())
	if err != nil {
		return restorestream.Fault(protocol.ErrPrivateRestoreLayout, err)
	}
	if !pin.Equal(root) {
		return errors.Join(protocol.ErrPrivateRestoreLayout, taskfault.ErrIdentityMismatch)
	}
	if !supervisorroot.IsPrivateConfig(root.Root(), expected.ConfigPath) {
		return protocol.ErrBinding
	}
	current, found, err := bindingrecord.Read(root.Root())
	if err != nil {
		return err
	}
	if !found || current != expected {
		return protocol.ErrBinding
	}
	return ctx.Err()
}

func privateRestoreResolution(expected supervisorref.SupervisorRef, supplied pathcontext.Context) (pathcontext.Context, error) {
	recorded, present, err := pathcontext.FromBinding(expected)
	if err != nil {
		return pathcontext.Context{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	if present {
		if supplied != (pathcontext.Context{}) && !pathcontext.Same(recorded, supplied) {
			return pathcontext.Context{}, protocol.ErrBinding
		}
		return recorded, nil
	}
	if err = pathcontext.Validate(supplied); err != nil {
		return pathcontext.Context{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	return supplied, nil
}
