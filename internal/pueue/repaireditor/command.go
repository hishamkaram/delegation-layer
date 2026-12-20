package repaireditor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

func replaceRepairCommand(path, id, expected, replacement string, parent Parent) (resultErr error) {
	if expected == "" || replacement == "" || len(expected) > protocol.MaxControlBytes || len(replacement) > protocol.MaxControlBytes || strings.ContainsRune(replacement, 0) {
		return protocol.ErrConfiguration
	}
	files, err := openRepairCommandFiles(path, id, parent)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, files.close()) }()
	data, err := boundedio.ReadBounded(files.command, protocol.MaxControlBytes)
	if err != nil {
		return err
	}
	if string(data) != expected {
		return taskfault.ErrIdentityMismatch
	}
	if err = files.check(); err != nil {
		return err
	}
	if _, err = files.command.WriteAt([]byte(replacement), 0); err != nil {
		return err
	}
	if err = files.command.Truncate(int64(len(replacement))); err != nil {
		return err
	}
	return files.check()
}

type repairCommandFiles struct {
	path, id                 string
	parent                   Parent
	parentFile               *os.File
	root, directory, command *os.File
}

func (files repairCommandFiles) close() error {
	return privatepath.CloseFiles([]*os.File{files.command, files.directory, files.root, files.parentFile})
}

func (files repairCommandFiles) check() error {
	if err := checkRepairParent(files.parent, files.parentFile); err != nil {
		return err
	}
	if err := checkRepairEntry(files.parentFile, files.root, filepath.Base(files.path), true); err != nil {
		return err
	}
	return checkRepairChain(files.path, files.id, files.root, files.directory, files.command)
}

func openRepairCommandFiles(path, id string, parent Parent) (files repairCommandFiles, resultErr error) {
	files.path, files.id, files.parent = path, id, parent
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, files.close())
		}
	}()
	if filepath.Dir(path) != parent.path {
		return files, protocol.ErrConfiguration
	}
	var err error
	files.parentFile, err = privatepath.Open(parent.path)
	if err != nil {
		return files, err
	}
	if err = checkRepairParent(parent, files.parentFile); err != nil {
		return files, err
	}
	files.root, err = privatepath.Child(files.parentFile, filepath.Base(path), unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return files, err
	}
	if err = checkRepairEntry(files.parentFile, files.root, filepath.Base(path), true); err != nil {
		return files, err
	}
	if err = files.root.Chmod(0o700); err != nil {
		return files, err
	}
	files.directory, err = privatepath.Child(files.root, id, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return files, err
	}
	if err = checkRepairEntry(files.root, files.directory, id, true); err != nil {
		return files, err
	}
	if err = files.directory.Chmod(0o700); err != nil {
		return files, err
	}
	files.command, err = privatepath.Child(files.directory, "command", unix.O_RDWR)
	if err != nil {
		return files, err
	}
	if err = files.check(); err != nil {
		return files, err
	}
	return files, files.command.Chmod(0o600)
}

func checkRepairRoot(path string, root *os.File) error {
	var descriptor, named unix.Stat_t
	if err := unix.Fstat(int(root.Fd()), &descriptor); err != nil {
		return err
	}
	if err := unix.Lstat(path, &named); err != nil {
		return err
	}
	if privatestat.Check(&descriptor, os.Geteuid(), true) != privatestat.Accepted {
		return fmt.Errorf("%w: repair temporary directory must be private (mode %#o)", task.ErrEvidenceFault, uint32(descriptor.Mode)&0o7777)
	}
	if descriptor.Dev != named.Dev || descriptor.Ino != named.Ino || descriptor.Mode != named.Mode {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func checkRepairChain(path, id string, root, dir, file *os.File) error {
	if err := checkRepairRoot(path, root); err != nil {
		return err
	}
	if err := checkRepairEntry(root, dir, id, true); err != nil {
		return err
	}
	return checkRepairEntry(dir, file, "command", false)
}

func checkRepairEntry(parent, file *os.File, name string, directory bool) error {
	var descriptor, named unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &descriptor); err != nil {
		return err
	}
	if err := unix.Fstatat(int(parent.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	kind := uint32(unix.S_IFREG)
	if directory {
		kind = unix.S_IFDIR
	}
	// Rust creates these entries with the caller's umask (0775/0664 with 0002).
	// The pinned private 0700 parent is the access boundary. Validate native
	// ownership and identity before narrowing the held descriptors for I/O.
	mode := uint32(descriptor.Mode)
	if int64(descriptor.Uid) != int64(os.Geteuid()) || mode&0o7000 != 0 || mode&unix.S_IFMT != kind || (!directory && descriptor.Nlink != 1) {
		return fmt.Errorf("%w: unsafe repair entry type, owner, special bits or link count", task.ErrEvidenceFault)
	}
	if descriptor.Dev != named.Dev || descriptor.Ino != named.Ino || descriptor.Mode != named.Mode {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
