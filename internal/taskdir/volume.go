package taskdir

// Only Store can observe the retained directory, read private records and
// stage a create-once witness under the same maintenance lease.
import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/volumeorigin"
)

const volumeOriginName = "upgrade-origin.json"

func (s *Store) readVolumeOrigin(ctx context.Context) (volumeorigin.Record, bool, error) {
	var record volumeorigin.Record
	err := s.readRecordContext(ctx, filepath.Join(s.Root, volumeOriginName), &record)
	if task.RecordAbsent(err) {
		return volumeorigin.Record{}, false, nil
	}
	return record, err == nil, err
}

func (p RootPin) directory() volumeorigin.Directory {
	return volumeorigin.Directory{Path: p.root, RootID: p.rootID, Device: p.device, Inode: p.inode}
}

func (s *Store) upgradeDevice(ctx context.Context, dir *os.File, pin RootPin) (uint64, error) {
	record, found, err := s.readVolumeOrigin(ctx)
	if err != nil || !found {
		return pin.Device(), err
	}
	now, supported, err := volumeorigin.Observe(dir, pin.directory())
	if err != nil {
		return 0, err
	}
	if !supported {
		return 0, fmt.Errorf("%w: original startup volume unavailable", taskfault.ErrIdentityMismatch)
	}
	if err = record.Verify(now); err != nil {
		return 0, err
	}
	return record.Device, ctx.Err()
}

// PreserveUpgradeOriginContext may only be called before initiating an
// upgrade, after the participating services and their current token match.
// A retained operation cannot enroll itself. Manually reconciled roots keep
// their explicit acceptance and unsupported volumes retain exact checks.
func (s *Store) PreserveUpgradeOriginContext(ctx context.Context, expected string) (resultErr error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	if err = s.maintLock.LockSH(ctx); err != nil {
		return err
	}
	defer func() { resultErr = prooferr.JoinOutcome(resultErr, s.maintLock.Unlock()) }()
	pin, err := s.PinRootContext(ctx)
	if err != nil {
		return err
	}
	token, err := s.RootTokenContext(ctx)
	if err != nil {
		return err
	}
	if token != expected {
		return taskfault.ErrIdentityMismatch
	}
	root, _, err := s.readRootContextRecord(ctx)
	if err != nil || root.ContextBinding != nil {
		return err
	}
	_, found, err := s.readVolumeOrigin(ctx)
	if err != nil {
		return err
	}
	if found {
		return s.acknowledgeDirectory(s.Root)
	}
	return s.publishVolumeOrigin(ctx, pin)
}

func (s *Store) publishVolumeOrigin(ctx context.Context, pin RootPin) error {
	dir, err := s.openDir(s.Root)
	if err != nil {
		return err
	}
	now, supported, observeErr := volumeorigin.Observe(dir, pin.directory())
	if err = errors.Join(observeErr, dir.Close()); err != nil || !supported {
		return err
	}
	origin, err := now.Seal()
	if err != nil {
		return err
	}
	data, err := recordcodec.MarshalControl(origin)
	if err != nil {
		return err
	}
	if err = s.commitVolumeOrigin(ctx, origin, data); err != nil {
		return err
	}
	current, err := s.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !pin.Equal(current) {
		return taskfault.ErrIdentityMismatch
	}
	return ctx.Err()
}

func (s *Store) commitVolumeOrigin(ctx context.Context, origin volumeorigin.Record, data []byte) error {
	_, cleanup, write := s.stageDerivedReaderOwnedContext(ctx, s.Root, volumeOriginName, bytes.NewReader(data), s.faultInjector)
	winner, found, read := s.readVolumeOrigin(context.WithoutCancel(ctx))
	if read != nil || !found {
		return prooferr.JoinOutcome(write, cleanup, read, prooferr.ErrUncertainDurability)
	}
	if winner != origin {
		return prooferr.Classify(task.ErrInvariantFault, write, cleanup)
	}
	if stageoutcome.Winner(write, cleanup) {
		write = nil
	}
	return prooferr.JoinOutcome(write, cleanup, s.acknowledgeDirectory(s.Root))
}
