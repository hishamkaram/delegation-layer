// Package launch selects the OpenCode launch dialect bound to a recorded profile.
package launch

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
)

const (
	Provider           = config.ProviderOpenCodeRun
	ModeReadOnly       = config.ModeReadOnly
	ModeWorkspaceWrite = config.ModeWorkspaceWrite
	// Mode is the provider's default/primary profile and is kept as an alias
	// for callers that use the single-mode provider convention.
	Mode                 = ModeWorkspaceWrite
	ProfileRevision      = "opencode-direct-cli-v1"
	OutputWriterContract = ""
)
