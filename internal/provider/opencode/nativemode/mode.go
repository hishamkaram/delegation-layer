package nativemode

import (
	"errors"
	"fmt"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
)

var ErrUnsupportedProfile = errors.New("unsupported-effective-config")

const (
	ReadOnlyAgent       = "plan"
	WorkspaceWriteAgent = "build"
)

// Agent returns the native primary agent selected by a permission mode.
func Agent(mode string) (string, error) {
	switch mode {
	case opconfig.ModeReadOnly:
		return ReadOnlyAgent, nil
	case opconfig.ModeWorkspaceWrite:
		return WorkspaceWriteAgent, nil
	default:
		return "", fmt.Errorf("%w: unsupported OpenCode native permission mode", ErrUnsupportedProfile)
	}
}

func ExplicitEffort(effort string) bool { return effort != "" && effort != "default" }
