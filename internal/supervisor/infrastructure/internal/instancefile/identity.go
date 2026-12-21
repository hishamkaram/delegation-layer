// Package instancefile pins the native identity and access mode of an
// infrastructure lease. It neither acquires locks nor owns the descriptor.
package instancefile

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

// Name identifies the shared instance lease in the pinned root.
const Name = ".infrastructure-owner.lock"

// Identity records the private path and inode established at adoption.
type Identity struct {
	path  string
	dev   uint64
	inode uint64
}

// Path returns the original binding even after descriptor closure.
func (l *Identity) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Protect sets close-on-exec before validating even the parent path.
// A valid descriptor alone cannot prove a flock or resident authority.
func Protect(file *os.File, path string) (*Identity, error) {
	fd := file.Fd()
	flags, err := unix.FcntlInt(fd, unix.F_GETFD, 0)
	if err != nil {
		return nil, fmt.Errorf("read instance descriptor flags: %w", err)
	}
	if _, err = unix.FcntlInt(fd, unix.F_SETFD, flags|unix.FD_CLOEXEC); err != nil {
		return nil, fmt.Errorf("protect instance descriptor: %w", err)
	}
	if err = ValidateParent(path); err != nil {
		return nil, err
	}
	var stat unix.Stat_t
	if err = unix.Fstat(int(fd), &stat); err != nil {
		return nil, err
	}
	identity := &Identity{path: path, dev: uint64(stat.Dev), inode: uint64(stat.Ino)}
	if err = identity.Validate(file); err != nil {
		return nil, err
	}
	return identity, nil
}

// ValidateParent requires an existing private directory and canonical absolute path.
func ValidateParent(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("instance lease path must be clean and absolute: %w", os.ErrInvalid)
	}
	var stat unix.Stat_t
	if err := unix.Lstat(filepath.Dir(path), &stat); err != nil {
		return err
	}
	if privatestat.Check(&stat, os.Geteuid(), true) != privatestat.Accepted {
		return fmt.Errorf("instance lease parent is not private: %w", task.ErrEvidenceFault)
	}
	return nil
}

// Validate rechecks the original binding and descriptor flags under the caller’s lease.
func (l Identity) Validate(file *os.File) error {
	var descriptor, visible unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &descriptor); err != nil {
		return err
	}
	if err := unix.Lstat(l.path, &visible); err != nil {
		return err
	}
	if privatestat.Check(&descriptor, os.Geteuid(), false) != privatestat.Accepted ||
		privatestat.Check(&visible, os.Geteuid(), false) != privatestat.Accepted ||
		uint64(descriptor.Dev) != l.dev || uint64(descriptor.Ino) != l.inode ||
		uint64(visible.Dev) != l.dev || uint64(visible.Ino) != l.inode {
		return fmt.Errorf("instance lease identity changed: %w", task.ErrEvidenceFault)
	}
	flags, err := unix.FcntlInt(file.Fd(), unix.F_GETFD, 0)
	if err != nil {
		return err
	}
	if flags&unix.FD_CLOEXEC == 0 {
		return fmt.Errorf("instance descriptor is not close-on-exec: %w", task.ErrEvidenceFault)
	}
	access, err := unix.FcntlInt(file.Fd(), unix.F_GETFL, 0)
	if err != nil {
		return err
	}
	if access&unix.O_ACCMODE != unix.O_RDWR {
		return fmt.Errorf("instance descriptor is not read-write: %w", task.ErrEvidenceFault)
	}
	return nil
}

// ValidateHeld checks a caller-owned descriptor before it is used. The
// caller serializes closure and supplies a non-nil context.
func (l *Identity) ValidateHeld(ctx context.Context, file *os.File) error {
	if file == nil {
		return os.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.Validate(file)
}
