package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/filedigest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"

	"golang.org/x/sys/unix"
)

func (s *Store) openDir(path string) (*os.File, error) {
	rel, err := privatefile.Relative(s.Root, path)
	if err != nil {
		return nil, err
	}
	current, err := s.rootHandle.Open(".")
	if err != nil {
		return nil, err
	}
	return privatefile.Descend(current, rel, path)
}

// UnsafeEntry names the saved file or folder whose owner or mode is the whole
// refusal. Repairing the owner and mode makes such an entry usable again.
func UnsafeEntry(err error) (name string, folder, ok bool) {
	unsafe, whole := privatefile.UnsafeOnly(err)
	if !whole || unsafe.WrongType {
		return "", false, false
	}
	return unsafe.Name(), unsafe.Directory, true
}

func (s *Store) openFile(path string, flags int) (*os.File, error) {
	f, _, err := s.openPrivateFile(path, flags)
	return f, err
}

// The creation result outlives the descriptor. An exclusive stage belongs
// to this attempt even when validation or parent close then fails.
func (s *Store) openPrivateFile(path string, flags int) (*os.File, bool, error) {
	dir, err := s.openDir(filepath.Dir(path))
	if err != nil {
		return nil, false, err
	}
	f, err := privatefile.OpenLeafAt(dir, filepath.Base(path), path, flags)
	created := err == nil && flags&unix.O_CREAT != 0 && flags&unix.O_EXCL != 0
	if err == nil {
		err = privatefile.Validate(f, false)
	}
	f, err = privatefile.FinishOpen(dir, f, err)
	return f, created, err
}

func (s *Store) exists(path string) (bool, error) {
	f, err := s.openFile(path, unix.O_RDONLY)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = f.Close()
	return err == nil, err
}

func (s *Store) readRecord(path string, dst any) (resultErr error) {
	defer func() {
		if resultErr != nil {
			resultErr = recordfault.Fact(s.Root, s.RootID, path, resultErr)
		}
	}()
	f, err := s.openFile(path, unix.O_RDONLY)
	if err != nil {
		return recordfault.Open(err)
	}
	b, readErr := boundedio.ReadControlRecord(f)
	if errors.Is(readErr, controlrecord.ErrControlRecordTooBig) {
		readErr = recordfault.Content(readErr)
	} else if readErr != nil {
		readErr = recordfault.IO(readErr)
	}
	readErr = privatefile.FinishRead(f, readErr, recordfault.IO)
	if readErr != nil {
		return readErr
	}
	if err = controlrecord.DecodeStrict(b, dst); err != nil {
		return recordfault.Content(err)
	}
	return nil
}

func (s *Store) readRecordContext(ctx context.Context, path string, dst any) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.Join(s.readRecord(path, dst), ctx.Err())
}

func (s *Store) readBytes(path string, limit int64) ([]byte, error) {
	f, err := s.openFile(path, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	b, readErr := boundedio.ReadBounded(f, limit)
	return b, privatefile.FinishRead(f, readErr, recordfault.IO)
}

func (s *Store) readBytesContext(ctx context.Context, path string, limit int64) ([]byte, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b, err := s.readBytes(path, limit)
	return b, errors.Join(err, ctx.Err())
}

// readDigest hashes at most limit+1 bytes of a rooted private file without
// retaining them. Only the bytes actually read establish the returned identity.
func (s *Store) readDigest(path string, limit int64) (string, int64, error) {
	f, err := s.openFile(path, unix.O_RDONLY)
	if err != nil {
		return "", 0, err
	}
	digest, size, readErr := filedigest.Read(f, limit)
	return digest, size, privatefile.FinishRead(f, readErr, recordfault.IO)
}

func (s *Store) readDigestContext(ctx context.Context, path string, limit int64) (string, int64, error) {
	if ctx == nil {
		return "", 0, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	digest, size, err := s.readDigest(path, limit)
	return digest, size, errors.Join(err, ctx.Err())
}

func (s *Store) barrierDir(path string) error {
	f, err := s.openDir(path)
	if err != nil {
		return err
	}
	return errors.Join(diskbarrier.BarrierFile(f), f.Close())
}

func (s *Store) unlink(path string) (cleanupErr, unlinkErr error) {
	dir, err := s.openDir(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	err = unix.Unlinkat(int(dir.Fd()), filepath.Base(path), 0)
	return dir.Close(), err
}

// link keeps namespace effects separate from releasing traversal handles.
// A successful link must still be barriered after a descriptor close error.
func (s *Store) link(from, to string) (cleanupErr, linkErr error) {
	parent, err := s.openDir(filepath.Dir(from))
	if err != nil {
		return nil, err
	}
	dest, err := s.openDir(filepath.Dir(to))
	if err != nil {
		return parent.Close(), err
	}
	linkErr = unix.Linkat(int(parent.Fd()), filepath.Base(from), int(dest.Fd()), filepath.Base(to), 0)
	return errors.Join(dest.Close(), parent.Close()), linkErr
}

// Retry flushes every directory in the state-root chain, including preexisting
// entries: their existence cannot establish that an earlier parent sync succeeded.
func (s *Store) mkdir(path string, inj FaultInjector) error {
	return s.mkdirContext(context.Background(), path, inj)
}

// mkdirContext never creates a task directory itself: a writer for an existing
// task must not recreate tasks/<id> after it was retired. A missing task
// directory is classified through the retirement record.
func (s *Store) mkdirContext(ctx context.Context, path string, inj FaultInjector) error {
	return s.mkdirChainContext(ctx, path, inj, false)
}

// mkdirTaskDirectoryContext is the task creation path. Only creation, under
// the ID fence, may create tasks/<id>.
func (s *Store) mkdirTaskDirectoryContext(ctx context.Context, path string, inj FaultInjector) error {
	return s.mkdirChainContext(ctx, path, inj, true)
}

func (s *Store) mkdirChainContext(ctx context.Context, path string, inj FaultInjector, createTask bool) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	rel, err := privatefile.Relative(s.Root, path)
	if err != nil {
		return err
	}
	current := s.Root
	if rel == "." {
		return s.barrierDir(current)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for index, part := range parts {
		if err = ctx.Err(); err != nil {
			return err
		}
		next := filepath.Join(current, part)
		if index == 1 && parts[0] == "tasks" && !createTask {
			if err = s.requireExistingTaskDirectoryContext(ctx, part, next); err != nil {
				return err
			}
		} else if err = s.mkdirAt(current, part); err != nil {
			return err
		}
		if err = s.barrierDirectoryEntry(next, current, inj); err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		current = next
	}
	return nil
}

func (s *Store) mkdirAt(parentPath, name string) error {
	parent, err := s.openDir(parentPath)
	if err != nil {
		return err
	}
	err = unix.Mkdirat(int(parent.Fd()), name, 0o700)
	if errors.Is(err, unix.EEXIST) {
		err = nil
	}
	return errors.Join(err, parent.Close())
}

// requireExistingTaskDirectoryContext observes an existing task directory
// without creating it. Absence after retirement is ErrTaskPruned.
func (s *Store) requireExistingTaskDirectoryContext(ctx context.Context, id, path string) error {
	directory, err := s.openDir(path)
	if err != nil {
		return s.ClassifyTaskAbsence(ctx, id, err)
	}
	return directory.Close()
}

func (s *Store) barrierDirectoryEntry(child, parent string, inj FaultInjector) error {
	if inj != nil {
		if err := inj.OnDirBarrier(child); err != nil {
			return err
		}
	}
	if err := s.barrierDir(child); err != nil {
		return err
	}
	if inj != nil {
		if err := inj.OnParentDirBarrier(parent); err != nil {
			return err
		}
	}
	return s.barrierDir(parent)
}

// entryExists observes the name without opening or following its target. It is
// used only for presence diagnostics; authority always uses validated openFile.
func (s *Store) entryExists(path string) (bool, error) {
	dir, err := s.openDir(filepath.Dir(path))
	if err != nil {
		return false, err
	}
	var st unix.Stat_t
	err = unix.Fstatat(int(dir.Fd()), filepath.Base(path), &st, unix.AT_SYMLINK_NOFOLLOW)
	exists := err == nil
	if task.RecordAbsent(err) {
		err = nil
	}
	err = errors.Join(err, dir.Close())
	return exists && err == nil, err
}
