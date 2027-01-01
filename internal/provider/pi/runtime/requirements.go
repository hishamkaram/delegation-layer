package runtime

import (
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// RuntimeRequirements describes the command-level capabilities used by one Pi
// launch mode. It is intentionally version-independent: the shared supervised
// probe accepts any CLI release that advertises the flags used by that mode.
// The omitted mode preserves the read-only catalog description.
func RuntimeRequirements(mode ...string) providercontract.RuntimeCapability {
	selected := picontract.ModeReadOnly
	if len(mode) > 0 && mode[0] != "" {
		selected = mode[0]
	}
	if selected == picontract.ModeWorkspaceWrite {
		return providercontract.RuntimeCapability{RequiredFlags: []string{
			"--mode", "--tools", "--model", "--thinking", "--session",
		}}
	}
	return providercontract.RuntimeCapability{
		HelpArgs: []string{"--no-extensions"},
		RequiredFlags: []string{
			"--mode", "--tools", "--model", "--thinking", "--session", "--session-dir", "--no-extensions",
		},
	}
}

func HistoricalNativeRuntimeRequirements() providercontract.RuntimeCapability {
	return providercontract.RuntimeCapability{
		HelpArgs:      []string{},
		RequiredFlags: []string{"--mode", "--tools", "--model", "--thinking", "--session"},
	}
}

// workspaceWriteV7RuntimeRequirements preserves the runtime probe bound to
// workspace-write v7 tasks. Their recorded launch relied on Pi's native tool
// default and therefore did not require the --tools flag.
func WorkspaceWriteV7RuntimeRequirements() providercontract.RuntimeCapability {
	return providercontract.RuntimeCapability{
		RequiredFlags: []string{
			"--mode", "--model", "--thinking", "--session",
		},
	}
}

func LegacyRuntimeRequirements() providercontract.RuntimeCapability {
	return providercontract.RuntimeCapability{
		HelpArgs: []string{"--no-extensions", "--offline"},
		RequiredFlags: []string{
			"--mode", "--tools", "--model", "--thinking", "--session", "--session-dir", "--no-extensions", "--offline",
		},
	}
}

func ResolveExecutable(environment []string) (providercli.CLIInfo, error) {
	info, err := providercli.LocateCLI("pi", environment)
	if err != nil {
		return providercli.CLIInfo{}, prooferr.WithClass(picontract.ErrUnsupportedProfile, err)
	}
	return info, nil
}
