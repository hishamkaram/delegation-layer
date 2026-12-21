//go:build darwin || linux

package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"

	"golang.org/x/sys/unix"
)

// ErrUnsupportedFilesystem indicates that required storage operations are unavailable.
var ErrUnsupportedFilesystem = errors.New("unsupported filesystem: state root does not support required durable operations")

func checkPlatformFilesystemPolicy(rootPath string) error {
	_ = rootPath
	return nil
}

// ProbeFilesystemSupport verifies hardlinks, file/directory sync barriers,
// and flock support without allowlisting a filesystem type.
func (s *Store) ProbeFilesystemSupport() (resultErr error) {
	if err := s.maintLock.LockSHNonblocking(); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, s.maintLock.Unlock()) }()
	return s.probeFilesystemSupport(context.Background())
}

// ProbeFilesystemSupportContext waits for maintenance access only within ctx.
// Once a probe file is opened, its writes, barriers and cleanup remain owned.
func (s *Store) ProbeFilesystemSupportContext(ctx context.Context) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.maintLock.LockSH(ctx); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, s.maintLock.Unlock()) }()
	return s.probeFilesystemSupport(ctx)
}

func (s *Store) probeFilesystemSupport(ctx context.Context) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkPlatformFilesystemPolicy(s.Root); err != nil {
		return err
	}

	probeID, idErr := randomid.NewRandomID()
	if idErr != nil {
		return fmt.Errorf("filesystem probe id: %w", idErr)
	}
	probeParent := filepath.Join(s.Root, ".probe")
	probeDir := filepath.Join(probeParent, probeID)
	if err := ctx.Err(); err != nil {
		return err
	}
	created, createErr := s.mkdirProbeScratch(probeParent, probeID)
	retain := false
	defer func() {
		if !created || retain {
			return
		}
		rel, err := privatefile.Relative(s.Root, probeDir)
		if err != nil {
			resultErr = errors.Join(resultErr, err)
			return
		}
		resultErr = errors.Join(resultErr, s.rootHandle.RemoveAll(rel))
	}()

	if createErr != nil {
		return fmt.Errorf("filesystem probe mkdir: %w", createErr)
	}
	retain, resultErr = s.probeFilesystemOperations(ctx, probeDir)
	return resultErr
}

// mkdirProbeScratch creates this probe's private scratch directory. Scratch is
// never authority and is removed after the probe, so its directory entries are
// not made durable: only the file and hard-link barriers below are capability
// proof. The random leaf is created exclusively so one probe never adopts, and
// later removes, another probe's scratch.
func (s *Store) mkdirProbeScratch(parentPath, name string) (created bool, resultErr error) {
	if err := s.mkdirAt(s.Root, filepath.Base(parentPath)); err != nil {
		return false, err
	}
	parent, err := s.openDir(parentPath)
	if err != nil {
		return false, err
	}
	err = unix.Mkdirat(int(parent.Fd()), name, 0o700)
	created = err == nil
	if err = errors.Join(err, parent.Close()); err != nil {
		return created, err
	}
	scratch, err := s.openDir(filepath.Join(parentPath, name))
	if err != nil {
		return true, err
	}
	return true, scratch.Close()
}

// openProbeLock creates the probe's lock inode exclusively and validates it like
// any private lock, without the durability barriers a persistent lock needs:
// the probe proves flock support, and the inode is deleted with its scratch.
func (s *Store) openProbeLock(path string) (*filelease.Opening, error) {
	return filelease.OpenExclusiveProbe(path, s.openFile, s.lockHooks)
}

func (s *Store) probeFilesystemOperations(ctx context.Context, probeDir string) (retain bool, resultErr error) {
	if err := s.probePublication(ctx, probeDir); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	opening, err := s.openProbeLock(filepath.Join(probeDir, ".probe.lock"))
	if err != nil {
		return false, fmt.Errorf("filesystem probe lock open: %w", err)
	}
	lock := opening.Borrow()
	if err = lock.LockSH(ctx); err != nil {
		resultErr = fmt.Errorf("filesystem probe lock SH: %w", err)
	} else if err = lock.Unlock(); err != nil {
		resultErr = fmt.Errorf("filesystem probe unlock: %w", err)
	}
	if err = opening.Discard(); err != nil {
		return true, errors.Join(resultErr, fmt.Errorf("filesystem probe retained scratch %s after lock close: %w", probeDir, err))
	}
	return false, resultErr
}

func (s *Store) probePublication(ctx context.Context, probeDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fPath := filepath.Join(probeDir, "probe.file")
	f, err := s.openFile(fPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return fmt.Errorf("filesystem probe open: %w", err)
	}
	if _, err := f.Write([]byte("probe")); err != nil {
		return errors.Join(fmt.Errorf("filesystem probe write: %w", err), f.Close())
	}
	if err := diskbarrier.BarrierFile(f); err != nil {
		return errors.Join(fmt.Errorf("filesystem probe file barrier: %w", err), f.Close())
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("filesystem probe close: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	linkPath := filepath.Join(probeDir, "probe.link")
	linkCleanup, linkErr := s.link(fPath, linkPath)
	if linkErr != nil {
		return errors.Join(fmt.Errorf("filesystem probe hardlink unsupported: %w", linkErr), linkCleanup)
	}

	if err := s.barrierDir(probeDir); err != nil {
		return errors.Join(fmt.Errorf("filesystem probe dir barrier: %w", err), linkCleanup)
	}
	return linkCleanup
}
