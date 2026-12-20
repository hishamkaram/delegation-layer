package launchproject

import (
	"context"
	"errors"
	"os"

	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
	"golang.org/x/sys/unix"
)

// Only the single child bootstrap calls this process-wide chdir operation.
// Parent runners retain their own cwd and their original custody descriptor.
func EnterInherited(fd int, identity taskdirectory.DirectoryIdentity) (resultErr error) {
	file := os.NewFile(uintptr(fd), "delegate-provider-project")
	if file == nil {
		return taskfault.ErrIdentityMismatch
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	if err := validateProjectFile(file, identity); err != nil {
		return err
	}
	var visible unix.Stat_t
	if err := unix.Stat(identity.Path, &visible); err != nil {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	if visible.Mode&unix.S_IFMT != unix.S_IFDIR || uint64(visible.Dev) != identity.Device || uint64(visible.Ino) != identity.Inode {
		return taskfault.ErrIdentityMismatch
	}
	if err := file.Chdir(); err != nil {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	if err := unix.Stat(".", &visible); err != nil {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	if uint64(visible.Dev) != identity.Device || uint64(visible.Ino) != identity.Inode {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// The child selects the current path only after the guardian's positive token.
// The selection owns its descriptors and closes all of them before provider exec.
func EnterPath(binding taskconnector.ConnectorContext) (resultErr error) {
	selection, err := projectdir.OpenPath(context.Background(), binding)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, selection.Close()) }()
	if err = selection.File().Chdir(); err != nil {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	return nil
}
