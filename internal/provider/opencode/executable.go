package opencode

import (
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func resolveExecutable(environment []string) (providercli.CLIInfo, error) {
	info, err := providercli.LocateCLI("opencode", environment)
	if err != nil {
		return providercli.CLIInfo{}, prooferr.WithClass(nativemode.ErrUnsupportedProfile, err)
	}
	return info, nil
}
