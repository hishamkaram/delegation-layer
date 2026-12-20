package profilelock

import (
	"context"
	"errors"
	"os"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/deadline"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/privatemode"

	"github.com/hishamkaram/delegation-layer/internal/config"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"golang.org/x/sys/unix"
)

// WithProfileLock coordinates foreground serve startup without requiring an
// installed OS service manager. The profile's runtime identity lease is a
// separate lock, acquired by action before this startup decision is released.
func WithProfileLock(ctx context.Context, profileDirectory string, action func() error) error {
	if err := deadline.Require(ctx); err != nil {
		return err
	}
	canonical, err := config.CanonicalizePath(profileDirectory)
	if err != nil || canonical != profileDirectory {
		return errors.Join(servicedef.ErrConfiguration, err)
	}
	profile, err := os.Lstat(profileDirectory)
	if err != nil {
		return err
	}
	return WithIdentity(ctx, profileDirectory, profile, action)
}

func WithIdentity(ctx context.Context, profileDirectory string, profile os.FileInfo, action func() error) (resultErr error) {
	if action == nil {
		return servicedef.ErrConfiguration
	}
	if err := deadline.Require(ctx); err != nil {
		return err
	}
	current, err := os.Lstat(profileDirectory)
	if err != nil || !os.SameFile(current, profile) {
		return errors.Join(servicedef.ErrConfiguration, err)
	}
	if err = privatemode.Directory(current, os.Getuid(), true); err != nil {
		return err
	}
	lock, err := filelease.OpenDirectoryLock(profileDirectory, filelease.LockLevelNone)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Close()) }()
	if err = lock.LockEX(ctx); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Unlock()) }()
	var held unix.Stat_t
	if err = unix.Fstat(lock.Fd(), &held); err != nil {
		return err
	}
	frozen, ok := profile.Sys().(*syscall.Stat_t)
	if !ok || held.Dev != frozen.Dev || held.Ino != frozen.Ino {
		return servicedef.ErrConfiguration
	}
	current, err = os.Lstat(profileDirectory)
	if err != nil || !os.SameFile(current, profile) {
		return errors.Join(servicedef.ErrConfiguration, err)
	}
	return action()
}
