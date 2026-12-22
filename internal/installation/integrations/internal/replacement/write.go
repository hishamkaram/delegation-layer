// Package replacement changes only existing, inspected, non-executable
// documents. Exchange refuses a removed destination. Keep the predecessor
// until the entire update, including its ownership receipt, has succeeded.
package replacement

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
)

type File struct {
	Path   string
	Before unix.Stat_t
	Data   []byte
}

type stage struct {
	File
	dir     *os.File
	temp    string
	after   unix.Stat_t
	swapped bool
}

// Apply rolls back completed exchanges on a later failure. An uncertain
// identity is never deleted. The caller reports a pending integration.
func Apply(ctx context.Context, changes []File) (resultErr error) {
	var pending []*stage
	defer func() {
		rollback := resultErr != nil
		for index := len(pending) - 1; index >= 0; index-- {
			s := pending[index]
			resultErr = errors.Join(resultErr, s.finish(rollback), s.dir.Close())
		}
	}()
	for _, change := range changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		dir, err := os.Open(filepath.Dir(change.Path))
		if err != nil {
			return err
		}
		s := &stage{File: change, dir: dir, temp: ".delegate-update-" + rand.Text()}
		pending = append(pending, s)
		if err = s.prepare(); err != nil {
			return err
		}
	}
	for _, s := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *stage) prepare() (resultErr error) {
	if s.Before.Mode&unix.S_IFMT != unix.S_IFREG || s.Before.Mode&0o7133 != 0 ||
		s.Before.Mode&0o200 == 0 || s.Before.Nlink != 1 || int(s.Before.Uid) != os.Geteuid() {
		return os.ErrPermission
	}
	fd, err := unix.Openat(int(s.dir.Fd()), s.temp, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), s.temp)
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, unix.Fstat(fd, &s.after))
		}
		resultErr = errors.Join(resultErr, file.Close())
	}()
	if err = unix.Fstat(fd, &s.after); err != nil {
		return err
	}
	if s.after.Gid != s.Before.Gid || s.after.Uid != s.Before.Uid {
		return os.ErrPermission
	}
	if err = CheckPermissions(file); err != nil {
		return err
	}
	if _, err = file.Write(s.Data); err != nil {
		return err
	}
	if err = file.Chmod(os.FileMode(s.Before.Mode & 0o777)); err != nil {
		return err
	}
	if err = unix.Fstat(fd, &s.after); err != nil {
		return err
	}
	return diskbarrier.BarrierFile(file)
}

func (s *stage) check(name string, expected unix.Stat_t, before bool) error {
	var now unix.Stat_t
	if err := unix.Fstatat(int(s.dir.Fd()), name, &now, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if now.Dev != expected.Dev || now.Ino != expected.Ino || now.Uid != expected.Uid || now.Gid != expected.Gid ||
		now.Mode != expected.Mode || now.Nlink != 1 || now.Mtim != expected.Mtim || now.Size != expected.Size ||
		(before && now.Ctim != expected.Ctim) {
		return os.ErrInvalid
	}
	return nil
}

func (s *stage) commit() error {
	name := filepath.Base(s.Path)
	if err := errors.Join(s.check(name, s.Before, true), s.check(s.temp, s.after, true)); err != nil {
		return err
	}
	if err := exchange(int(s.dir.Fd()), s.temp, name); err != nil {
		return err
	}
	s.swapped = true
	return errors.Join(s.check(s.temp, s.Before, false), s.check(name, s.after, false), diskbarrier.BarrierFile(s.dir))
}

func (s *stage) finish(rollback bool) error {
	if s.after.Ino == 0 {
		return nil
	}
	if s.swapped && rollback {
		name := filepath.Base(s.Path)
		if err := errors.Join(s.check(s.temp, s.Before, false), s.check(name, s.after, false)); err != nil {
			return err
		}
		if err := exchange(int(s.dir.Fd()), s.temp, name); err != nil {
			return err
		}
		s.swapped = false
	}
	expected := s.after
	if s.swapped {
		expected = s.Before
	}
	if err := s.check(s.temp, expected, false); err != nil {
		return err
	}
	return errors.Join(unix.Unlinkat(int(s.dir.Fd()), s.temp, 0), diskbarrier.BarrierFile(s.dir))
}
