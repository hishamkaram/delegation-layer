package restorearchive

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

// Source identifies the selected native file, not a daemon or
// permission to act. Missing observations have the zero source.
type Source struct {
	device, inode, links uint64
	size, modified       int64
	mode                 uint32
}

func checkPrivateRestoreDirectory(ctx context.Context, parent, held *os.File, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var descriptor, named unix.Stat_t
	if err := unix.Fstat(int(held.Fd()), &descriptor); err != nil {
		return err
	}
	if err := unix.Fstatat(int(parent.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if privatestat.Check(&descriptor, os.Geteuid(), true) != privatestat.Accepted || privatestat.Check(&named, os.Geteuid(), true) != privatestat.Accepted || descriptor.Dev != named.Dev || descriptor.Ino != named.Ino {
		return taskfault.ErrIdentityMismatch
	}
	return ctx.Err()
}

func privateRestoreFileSource(file *os.File, config bool) (Source, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return Source{}, err
	}
	mode := uint32(stat.Mode)
	if int64(stat.Uid) != int64(os.Geteuid()) || mode&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 || mode&0o7111 != 0 {
		return Source{}, task.ErrEvidenceFault
	}
	if config && privatestat.Check(&stat, os.Geteuid(), false) != privatestat.Accepted {
		return Source{}, task.ErrEvidenceFault
	}
	info, err := file.Stat()
	if err != nil {
		return Source{}, err
	}
	return Source{device: uint64(stat.Dev), inode: uint64(stat.Ino), links: uint64(stat.Nlink), size: info.Size(), modified: info.ModTime().UnixNano(), mode: mode}, nil
}

func checkPrivateRestoreFile(ctx context.Context, parent, held *os.File, name string, expected Source, config bool) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := privateRestoreFileSource(held, config)
	if err != nil {
		return err
	}
	if current != expected {
		return taskfault.ErrIdentityMismatch
	}
	named, err := privatepath.Child(parent, name, unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, named.Close()) }()
	visible, err := privateRestoreFileSource(named, config)
	if err != nil {
		return err
	}
	if visible != expected {
		return taskfault.ErrIdentityMismatch
	}
	return ctx.Err()
}
