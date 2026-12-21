package taskdir

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/cachepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"golang.org/x/sys/unix"
)

// RemoveCacheRecord removes one exact disposable cache generation under the
// enclosing transaction. Family-number names belong to the cache owner; fixed
// authority records and message-ID records cannot be addressed by this API.
// The owner must retain verified newer generations before retiring an older one.
func (tx *ControlTransaction) RemoveCacheRecord(family string, sequence uint64, expected any) error {
	if err := tx.enter(); err != nil {
		return err
	}
	defer tx.leave()
	name, err := cachepath.Name(family, sequence)
	if err != nil {
		return err
	}
	data, err := recordcodec.MarshalControl(expected)
	if err != nil {
		return err
	}
	if err = tx.matchCanonical(name, data); err != nil {
		return err
	}
	if err = tx.requireWriting(); err != nil {
		return err
	}
	return tx.IndependentNative(tx.removeCacheRecord(name))
}

// removeCacheRecord unlinks one proven cache generation and makes the
// removal durable. Each failure is the removal's own fault.
func (tx *ControlTransaction) removeCacheRecord(name string) error {
	if err := tx.ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(tx.d.dir, name)
	if injector := tx.d.store.faultInjector; injector != nil {
		if err := injector.OnCleanupUnlink(path); err != nil {
			return err
		}
	}
	directory, err := tx.d.store.openDir(tx.d.dir)
	if err != nil {
		return err
	}
	err = errors.Join(unix.Unlinkat(int(directory.Fd()), name, 0), directory.Close())
	if err != nil {
		return err
	}
	if injector := tx.d.store.faultInjector; injector != nil {
		if err = injector.OnCleanupDirBarrier(tx.d.dir); err != nil {
			return err
		}
	}
	return tx.d.store.barrierDir(tx.d.dir)
}
