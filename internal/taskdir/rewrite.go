package taskdir

import (
	"context"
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

// rewrite replaces the one mutable record of a root directory. As for Put,
// validate the encoded record and prove all reads before staging. A failed
// rename or barrier grants nothing, even if the new record is visible.
func (tx *ControlTransaction) rewrite(directory, name string, record any) error {
	if err := tx.enter(); err != nil {
		return err
	}
	defer tx.leave()
	if tx.d.dir != filepath.Join(tx.d.store.Root, directory) || tx.observing {
		return task.ErrInvalidPermit
	}
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	if err = tx.requireWriting(); err != nil {
		return err
	}
	if err = tx.publishRewrite(name, data); err != nil {
		return tx.IndependentNative(err)
	}
	return afterRewriteStage(tx.compareCanonical(name, data, true))
}

// A context error from an I/O or proof boundary after stage creation is a
// failed write, not evidence that the caller canceled before the write.
func afterRewriteStage(err error) error {
	if prooferr.ContextInterruptionOnly(err) {
		return errors.Join(err, errors.New("record replacement interrupted after staging"))
	}
	return err
}

func (tx *ControlTransaction) publishRewrite(recordName string, data []byte) error {
	id, err := randomid.NewRandomID()
	if err != nil {
		return err
	}
	return tx.d.store.replaceFile(tx.ctx, stagename.Name(id), filepath.Join(tx.d.dir, recordName), data)
}

// replaceFile puts data in the place of one private file, or makes it, by way of a
// new file with the name of the stage. A reader sees either the old file or the new
// one. The caller holds the file's lock and makes the directory durable.
func (s *Store) replaceFile(ctx context.Context, name, dest string, data []byte) (result error) {
	dir := filepath.Dir(dest)
	parent, err := s.openDir(dir)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, parent.Close()) }()
	stage := filepath.Join(dir, name)
	file, err := s.openStageContext(ctx, stage, dest, s.faultInjector)
	if err != nil {
		return err
	}
	defer func() { result = afterRewriteStage(result) }()
	if err = stagefile.Write(file, data, dest, s.faultInjector); err != nil {
		err = errors.Join(err, file.Close())
	} else if err = stagefile.BarrierAndClose(file, dest, s.faultInjector); err == nil {
		err = unix.Renameat(int(parent.Fd()), name, int(parent.Fd()), filepath.Base(dest))
	}
	if err != nil {
		return prooferr.JoinOutcome(err, s.cleanupStage(stage, dest, s.faultInjector))
	}
	return nil
}
