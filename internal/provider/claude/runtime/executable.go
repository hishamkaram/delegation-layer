package runtime

import (
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func ResolveExecutable(environment []string) (providercli.CLIInfo, error) {
	info, err := providercli.LocateCLI("claude", environment)
	if err != nil {
		return providercli.CLIInfo{}, prooferr.WithClass(clcontract.ErrUnsupportedProfile, err)
	}
	return info, nil
}
