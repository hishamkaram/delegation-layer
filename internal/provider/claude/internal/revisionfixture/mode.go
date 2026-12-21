package revisionfixture

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
)

func OtherMode(mode string) string {
	if mode == config.ModeReadOnly {
		return config.ModeWorkspaceWrite
	}
	return config.ModeReadOnly
}
