package opencode

import (
	"fmt"

	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
)

func resolveExecutable(environment []string) (providercli.CLIInfo, error) {
	info, err := providercli.LocateCLI("opencode", environment)
	if err != nil {
		return providercli.CLIInfo{}, fmt.Errorf("%w: %w", nativemode.ErrUnsupportedProfile, err)
	}
	return info, nil
}
