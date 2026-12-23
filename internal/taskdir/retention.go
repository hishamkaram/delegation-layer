package taskdir

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
	"golang.org/x/sys/unix"
)

// SchedulerRetentionName is the only mutable scheduler host record. The
// host's generations, handover and stop evidence remain create-once.
const SchedulerRetentionName = "retention.json"

// ReplaceSchedulerRetention commits the H owner's checkpoint. As for Put,
// validate the encoded record and prove all reads before staging. A failed
// rename or barrier grants nothing, even if the new checkpoint is visible.
func (tx *ControlTransaction) ReplaceSchedulerRetention(record any) error {
	if err := tx.enter(); err != nil {
		return err
	}
	defer tx.leave()
	if tx.d.dir != filepath.Join(tx.d.store.Root, schedulerHostDirectory) || tx.observing {
		return task.ErrInvalidPermit
	}
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	if err = tx.requireWriting(); err != nil {
		return err
	}
	if err = tx.publishRetention(data); err != nil {
		return tx.IndependentNative(err)
	}
	return afterRetentionStage(tx.compareCanonical(SchedulerRetentionName, data, true))
}

// A context error from an I/O or proof boundary after stage creation is a
// failed write, not evidence that the caller canceled before the write.
func afterRetentionStage(err error) error {
	if prooferr.ContextInterruptionOnly(err) {
		return errors.Join(err, errors.New("retention checkpoint interrupted after staging"))
	}
	return err
}

func (tx *ControlTransaction) publishRetention(data []byte) (result error) {
	dir, store := tx.d.dir, tx.d.store
	parent, err := store.openDir(dir)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, parent.Close()) }()
	id, err := randomid.NewRandomID()
	if err != nil {
		return err
	}
	name := stagename.Name(id)
	stage, dest := filepath.Join(dir, name), filepath.Join(dir, SchedulerRetentionName)
	file, err := store.openStageContext(tx.ctx, stage, dest, store.faultInjector)
	if err != nil {
		return err
	}
	defer func() { result = afterRetentionStage(result) }()
	if err = stagefile.Write(file, data, dest, store.faultInjector); err != nil {
		err = errors.Join(err, file.Close())
	} else if err = stagefile.BarrierAndClose(file, dest, store.faultInjector); err == nil {
		err = unix.Renameat(int(parent.Fd()), name, int(parent.Fd()), SchedulerRetentionName)
	}
	if err != nil {
		return prooferr.JoinOutcome(err, store.cleanupStage(stage, dest, store.faultInjector))
	}
	return nil
}
