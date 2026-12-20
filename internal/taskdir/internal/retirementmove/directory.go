package retirementmove

import (
	"context"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"

	"golang.org/x/sys/unix"
)

// Capture reads the private task identity under the caller's pinned parent.
// The caller retains the descriptor and proves its release.
func Capture(ctx context.Context, tasks *os.File, id string) (taskretirement.TaskRetirementSource, error) {
	var err error
	var parent, child unix.Stat_t
	if err = unix.Fstat(int(tasks.Fd()), &parent); err != nil {
		return taskretirement.TaskRetirementSource{}, err
	}
	if err = unix.Fstatat(int(tasks.Fd()), id, &child, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return taskretirement.TaskRetirementSource{}, err
	}
	if privatestat.Check(&child, os.Geteuid(), true) != privatestat.Accepted || child.Dev != parent.Dev {
		return taskretirement.TaskRetirementSource{}, fmt.Errorf("%w: task directory is not a private directory on the state root filesystem", task.ErrEvidenceFault)
	}
	return taskretirement.TaskRetirementSource{Inode: uint64(child.Ino), ParentInode: uint64(parent.Ino)}, ctx.Err()
}

// Rename requires the task namespace lease and both pinned parents.
// It never consumes the handles. The caller must barrier both parents on success.
func Rename(ctx context.Context, tasks, trash *os.File, id string, source taskretirement.TaskRetirementSource, before func() error) error {
	var err error
	var parent, child, target, trashStat unix.Stat_t
	if err = unix.Fstat(int(tasks.Fd()), &parent); err != nil {
		return err
	}
	if err = unix.Fstat(int(trash.Fd()), &trashStat); err != nil {
		return err
	}
	if err = unix.Fstatat(int(tasks.Fd()), id, &child, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if uint64(parent.Ino) != source.ParentInode || trashStat.Dev != parent.Dev || !privatestat.DirectoryMatches(&child, &parent, source.Inode) {
		return fmt.Errorf("%w: task directory identity changed", taskretirement.ErrTaskRetirementConflict)
	}
	err = unix.Fstatat(int(trash.Fd()), id, &target, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		return fmt.Errorf("%w: retention trash entry already exists", taskretirement.ErrTaskRetirementConflict)
	}
	if !task.RecordAbsent(err) {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = before(); err != nil {
		return err
	}
	if err = unix.Renameat(int(tasks.Fd()), id, int(trash.Fd()), id); err != nil {
		return err
	}

	return nil
}
