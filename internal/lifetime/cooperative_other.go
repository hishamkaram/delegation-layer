//go:build !linux && !darwin

package lifetime

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

var (
	processSignalTerm            = syscall.Signal(15)
	processSignalKill            = syscall.Signal(9)
	errProcessNoSuchEntity error = scopeerr.ErrUnsupported
)

func configureProcessGroupCommand(*processGroupScope, *exec.Cmd) error {
	return scopeerr.ErrUnsupported
}

func configureProcessGroupOwner() error {
	return scopeerr.ErrUnsupported
}

func processGroupID(int) (int, error) {
	return 0, fmt.Errorf("%w: process-group observation", scopeerr.ErrUnsupported)
}

func startedProcessGroupID(pid int) (int, error) { return processGroupID(pid) }

func signalProcessGroup(int, syscall.Signal) error {
	return scopeerr.ErrUnsupported
}

func signalVerifiedProcessGroup(context.Context, *processGroupScope, int, []launchidentity.LaunchRef, syscall.Signal) error {
	return scopeerr.ErrUnsupported
}

func validateProcessGroupReferenceIdentifier(string) error { return scopeerr.ErrUnsupported }

func openProcessGroupPlatformState(context.Context, Ref) (string, processGroupPin, error) {
	return "", nil, scopeerr.ErrUnsupported
}

func bindProcessGroupPlatformState(*processGroupScope) error { return scopeerr.ErrUnsupported }

func processGroupPlatformReference(*processGroupScope) Ref { return Ref{} }

func validateProcessGroupLaunch(*processGroupScope, int, int) error { return scopeerr.ErrUnsupported }

func validateProcessGroupSignalTargets(*processGroupScope, map[int][]launchidentity.LaunchRef) error {
	return scopeerr.ErrUnsupported
}

func processGroupPlatformInfrastructure(*processGroupScope) []processidentity.ProcessRef { return nil }

func releaseProcessGroupPlatformState(*processGroupScope) error { return nil }

func destroyProcessGroupPlatformState(*processGroupScope) error { return scopeerr.ErrUnsupported }

func processGroupExists(int) (bool, error) {
	return false, scopeerr.ErrUnsupported
}

func processGroupMembersPresent(int, []launchidentity.LaunchRef) (bool, error) {
	return false, scopeerr.ErrUnsupported
}

func (*processGroupScope) discoverProcessScopeLaunches(context.Context, []launchidentity.LaunchRef, []launchidentity.LaunchRef, *processidentity.ProcessRef, []processidentity.ProcessRef, bool) ([]launchidentity.LaunchRef, error) {
	return nil, scopeerr.ErrUnsupported
}

func bindChild(_ *os.Process, wait func() error) childOperations {
	return childOperations{wait: wait, abort: func(context.Context, processidentity.ProcessRef) error { return scopeerr.ErrUnsupported }, kill: func() error { return scopeerr.ErrUnsupported }}
}
