// Package instanceprobe observes a free existing instance lease without creating one.
package instanceprobe

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"golang.org/x/sys/unix"
)

// Observe probes one existing instance inode under a temporary
// exclusive hold. It cannot create an election inode or confer resident/start
// authority. The callback observes only; Close releases this probe's reference.
func Observe(ctx context.Context, path string, observe func() error) (resultErr error) {
	if ctx == nil || observe == nil {
		return os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := instancefile.ValidateParent(path); err != nil {
		return err
	}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), path)
	identity, err := instancefile.Protect(file, path)
	if err != nil {
		return errors.Join(err, file.Close())
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	if err := identity.ValidateHeld(ctx, file); err != nil {
		return err
	}
	lockErr := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(lockErr, unix.EWOULDBLOCK) || errors.Is(lockErr, unix.EAGAIN) {
		return nil
	}
	if lockErr != nil {
		return lockErr
	}
	if checkErr := identity.Validate(file); checkErr != nil {
		return checkErr
	}
	return errors.Join(observe(), identity.Validate(file))
}
