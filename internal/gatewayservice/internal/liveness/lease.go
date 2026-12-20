// Package liveness owns the GUI child lock, no-start exclusion and release probe.
package liveness

import (
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/privatemode"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"golang.org/x/sys/unix"
)

type Lease struct{ file *os.File }

// Claim creates an exclusive child lease. A pre-existing alive file fences all later claims.
func Claim(path string) (*Lease, error) {
	alive, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(alive.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, errors.Join(err, alive.Close())
	}
	return &Lease{file: alive}, nil
}

func (l *Lease) Release() error {
	return errors.Join(unix.Flock(int(l.file.Fd()), unix.LOCK_UN), l.file.Close())
}

// WithNoStart runs the second no-claim check and publication under the
// same exclusive lock that protects a live child's result.
func WithNoStart(path string, publish func() error) (resultErr error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if errors.Is(err, os.ErrExist) {
		file, err = os.OpenFile(path, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	}
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	info, err := file.Stat()
	if err != nil || privatemode.Unit(info, os.Getuid()) != nil {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	if err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); errors.Is(err, unix.EWOULDBLOCK) {
		return guiupgrade.ErrUnknown
	} else if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, unix.Flock(int(file.Fd()), unix.LOCK_UN)) }()
	if err = diskbarrier.BarrierFile(file); err != nil {
		return err
	}
	return publish()
}

func Released(path string) (closed bool, resultErr error) {
	file, err := os.OpenFile(path, os.O_RDWR|unix.O_NOFOLLOW, 0)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	info, statErr := file.Stat()
	if statErr != nil || privatemode.Unit(info, os.Getuid()) != nil {
		return false, errors.Join(guiupgrade.ErrRecord, statErr)
	}
	if err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, unix.Flock(int(file.Fd()), unix.LOCK_UN)
}
