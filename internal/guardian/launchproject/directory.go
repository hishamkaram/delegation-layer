package launchproject

import (
	"os"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"golang.org/x/sys/unix"
)

// ProjectDirectory borrows runner-owned custody only for a native Start. The
// factory never closes File. Legacy launches inherit custody; path launches
// carry only the saved binding and select their own directory after release.
type ProjectDirectory struct {
	File    *os.File
	Context taskconnector.ProjectLaunchContext
}

const (
	FDOption   = "--project-fd"
	IDOption   = "--project-identity"
	PathOption = "--project-path-context"
)

// InheritsDescriptor reports whether the gate passes the borrowed file to its child.
func (p *ProjectDirectory) InheritsDescriptor() bool {
	return p != nil && !p.Context.Binding.Project.IsPath()
}

func (p *ProjectDirectory) Arguments(fd int) ([]string, error) {
	if p == nil {
		return nil, nil
	}
	observed := p.Context.Observed
	binding := p.Context.Binding
	if p.File == nil || !ValidIdentity(observed) || !binding.Project.MatchesObservation(observed) {
		return nil, taskfault.ErrIdentityMismatch
	}
	if err := validateProjectFile(p.File, observed); err != nil {
		return nil, err
	}
	if binding.Project.IsPath() {
		if err := ValidatePath(binding); err != nil {
			return nil, err
		}
		encoded, err := controlrecord.MarshalCanonical(binding)
		if err != nil || len(encoded) > controlrecord.MaxControlRecordSize {
			return nil, prooferr.Classify(task.ErrEvidenceFault, err)
		}
		return []string{PathOption, string(encoded)}, nil
	}
	identity, err := controlrecord.MarshalCanonical(observed)
	if err != nil {
		return nil, err
	}
	return []string{FDOption, strconv.Itoa(fd), IDOption, string(identity)}, nil
}

func ValidIdentity(identity taskdirectory.DirectoryIdentity) bool {
	return identity.Kind == "" && identity.Validate() == nil
}

func ValidatePath(binding taskconnector.ConnectorContext) error {
	if !binding.Project.IsPath() {
		return taskfault.ErrIdentityMismatch
	}
	return binding.Validate(nil, binding.Project.Path)
}

func validateProjectFile(file *os.File, identity taskdirectory.DirectoryIdentity) error {
	var held unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &held); err != nil {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	if held.Mode&unix.S_IFMT != unix.S_IFDIR || uint64(held.Dev) != identity.Device || uint64(held.Ino) != identity.Inode {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
