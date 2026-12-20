package runtime

import (
	"fmt"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
)

func ResolveExecutable(environment []string) (providercli.CLIInfo, error) {
	info, err := providercli.LocateCLI("claude", environment)
	if err != nil {
		return providercli.CLIInfo{}, fmt.Errorf("%w: %w", clcontract.ErrUnsupportedProfile, err)
	}
	return info, nil
}
