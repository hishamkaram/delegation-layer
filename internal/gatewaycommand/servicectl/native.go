package servicectl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/currentexec"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	gatewayrunner "github.com/hishamkaram/delegation-layer/internal/gatewayservice/runner"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/pathsearch"
)

type Selection struct {
	Profile     selectedprofile.Profile
	Executable  string
	Environment []string
	Services    ServiceFactory
}

func (c Selection) Native(executable string) (*gatewayservice.Manager, error) {
	var directory, managerExecutable string
	var platform servicedef.Platform
	switch runtime.GOOS {
	case "linux":
		platform = servicedef.Linux
		configDirectory, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		directory = filepath.Join(configDirectory, "systemd", "user")
		managerExecutable, err = pathsearch.LookPath("systemctl", c.Environment)
		if err != nil {
			return nil, errors.Join(servicefault.ErrManager, err)
		}
	case "darwin":
		platform = servicedef.MacOS
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		directory = filepath.Join(home, "Library", "LaunchAgents")
		managerExecutable = "/bin/launchctl"
	default:
		return nil, errors.New("gateway_service_platform_unsupported")
	}
	directory, err := config.CanonicalizePath(directory)
	if err != nil {
		return nil, err
	}
	managerExecutable, err = verifiedexec.LocatePath(managerExecutable)
	if err != nil {
		return nil, errors.Join(servicefault.ErrManager, err)
	}
	owner, err := currentexec.Resolve(c.Executable)
	if err != nil {
		return nil, err
	}
	runner, err := gatewayrunner.NewNativeRunner(owner, c.Environment)
	if err != nil {
		return nil, err
	}
	return gatewayservice.New(gatewayservice.Config{Platform: platform, ProfileDirectory: c.Profile.Directory, Executable: executable, Directory: directory, ManagerExecutable: managerExecutable, UID: os.Getuid(), Path: envsnapshot.Value(c.Environment, "PATH"), Runner: runner, RuntimeInactive: func(ctx context.Context) (bool, error) {
		return c.Profile.Client.RuntimeInactive(ctx, c.Profile.Directory)
	}})
}
