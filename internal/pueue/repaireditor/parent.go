package repaireditor

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

const (
	repairParentEnv = "DELEGATE_PUEUE_EDIT_PARENT"
	repairDeviceEnv = "DELEGATE_PUEUE_EDIT_PARENT_DEVICE"
	repairInodeEnv  = "DELEGATE_PUEUE_EDIT_PARENT_INODE"
)

// Parent is the private supervisor directory identity passed to native edit.
type Parent struct {
	path     string
	identity identity
}
type identity struct{ Device, Inode uint64 }

func (p Parent) Path() string { return p.path }

// Retained native-edit policy: Pueue owns its temporary directory lifecycle.
// If its CLI is killed, abandoned .tmp* entries under this parent are retained
// and reported with the interrupted edit's diagnostics. A pathname or missing
// CLI alone never authorizes deletion: a surviving editor/descendant may still
// use it. Delegate adds no automatic scavenger without proven actor closure.

func Pin(root string) (Parent, error) {
	path := filepath.Join(root, privatepath.SupervisorDirectory)
	file, err := privatepath.Open(path)
	if err != nil {
		return Parent{}, err
	}
	var stat unix.Stat_t
	err = unix.Fstat(int(file.Fd()), &stat)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return Parent{}, errors.Join(err, closeErr)
	}
	if privatestat.Check(&stat, os.Geteuid(), true) != privatestat.Accepted {
		return Parent{}, task.ErrEvidenceFault
	}
	return Parent{path: path, identity: identity{Device: uint64(stat.Dev), Inode: stat.Ino}}, nil
}

func checkRepairParent(parent Parent, file *os.File) error {
	var descriptor, named unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &descriptor); err != nil {
		return err
	}
	if err := unix.Lstat(parent.path, &named); err != nil {
		return err
	}
	if privatestat.Check(&descriptor, os.Geteuid(), true) != privatestat.Accepted || privatestat.Check(&named, os.Geteuid(), true) != privatestat.Accepted {
		return task.ErrEvidenceFault
	}
	if parent.identity != (identity{Device: uint64(descriptor.Dev), Inode: descriptor.Ino}) || descriptor.Dev != named.Dev || descriptor.Ino != named.Ino {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func repairActuatorEnvironment(environment []string, parent *Parent) []string {
	values := setEnvironment(environment, "TMPDIR", parent.path)
	values = setEnvironment(values, repairParentEnv, parent.path)
	values = setEnvironment(values, repairDeviceEnv, strconv.FormatUint(parent.identity.Device, 10))
	return setEnvironment(values, repairInodeEnv, strconv.FormatUint(parent.identity.Inode, 10))
}

func repairParentFromEnvironment(root, path string) (Parent, error) {
	parent := Parent{path: os.Getenv(repairParentEnv)}
	if parent.path != filepath.Join(root, privatepath.SupervisorDirectory) || filepath.Dir(path) != parent.path {
		return parent, protocol.ErrConfiguration
	}
	device, deviceErr := strconv.ParseUint(os.Getenv(repairDeviceEnv), 10, 64)
	inode, inodeErr := strconv.ParseUint(os.Getenv(repairInodeEnv), 10, 64)
	if deviceErr != nil || inodeErr != nil || inode == 0 || strconv.FormatUint(device, 10) != os.Getenv(repairDeviceEnv) || strconv.FormatUint(inode, 10) != os.Getenv(repairInodeEnv) {
		return parent, protocol.ErrConfiguration
	}
	parent.identity = identity{Device: device, Inode: inode}
	return parent, nil
}
