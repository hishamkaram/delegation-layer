package login

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/installation/internal/staged"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
)

var ErrConflict = errors.New("temporary login job differs from the requested upgrade")

// The coordinator holds the installation lease. Never follow a link to a
// different definition and never overwrite a preexisting file.
func (j job) update(ctx context.Context, arm bool) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := openDirectory(j.directory, arm)
	if !arm && pathstate.OnlyMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, dir.Close()) }()
	present, err := j.exact(dir)
	if err != nil {
		return err
	}
	if arm && !present {
		if err = j.publish(dir); err != nil {
			return err
		}
	}
	if err = diskbarrier.SyncDirectoryEntry(j.directory); err != nil {
		return err
	}
	if j.wants != "" {
		if err = j.link(arm); err != nil {
			return err
		}
	}
	if !arm && present {
		if err = dir.Remove(j.name); err != nil {
			return err
		}
		return diskbarrier.Directory(j.directory)
	}
	return nil
}

func openDirectory(path string, create bool) (*os.Root, error) {
	if !filepath.IsAbs(path) {
		return nil, os.ErrInvalid
	}
	if create {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !owned(info) {
		return nil, ErrConflict
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	held, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, held) {
		return nil, errors.Join(ErrConflict, err, dir.Close())
	}
	return dir, nil
}

func owned(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0o022 == 0
}

func (j job) exact(dir *os.Root) (bool, error) {
	info, err := dir.Lstat(j.name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || !owned(info) || info.Mode().Perm() != 0o600 {
		return false, ErrConflict
	}
	file, err := dir.OpenFile(j.name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	held, err := file.Stat()
	if err != nil || !os.SameFile(info, held) {
		return false, errors.Join(ErrConflict, err, file.Close())
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(len(j.data))+1))
	if err = errors.Join(err, file.Close()); err != nil {
		return false, err
	}
	if !bytes.Equal(data, j.data) {
		return false, ErrConflict
	}
	return true, nil
}

func (j job) publish(dir *os.Root) (result error) {
	id, err := randomid.NewRandomID()
	if err != nil {
		return err
	}
	file, stage, err := staged.Create(dir, ".delegate-job-"+id)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, stage.Cleanup(), diskbarrier.Directory(j.directory)) }()
	_, err = file.Write(j.data)
	if err = errors.Join(err, diskbarrier.BarrierFile(file), file.Close()); err != nil {
		return err
	}
	if err = stage.Link(j.name); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	present, checkErr := j.exact(dir)
	if checkErr != nil || !present {
		return errors.Join(ErrConflict, checkErr)
	}
	return nil
}

func (j job) link(arm bool) (result error) {
	path := filepath.Join(j.directory, j.wants)
	dir, err := openDirectory(path, arm)
	if !arm && pathstate.OnlyMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, dir.Close()) }()
	target := "../" + j.name
	if arm {
		if err = dir.Symlink(target, j.name); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	link, err := dir.Readlink(j.name)
	if !arm && errors.Is(err, os.ErrNotExist) {
		return diskbarrier.Directory(path)
	}
	if err != nil || link != target {
		return errors.Join(ErrConflict, err)
	}
	if !arm {
		if err = dir.Remove(j.name); err != nil {
			return err
		}
	}
	return diskbarrier.SyncDirectoryEntry(path)
}
