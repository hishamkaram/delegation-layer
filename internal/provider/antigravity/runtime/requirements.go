package runtime

import (
	"fmt"
	"slices"

	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/nativemode"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type Identity struct {
	Executable string `json:"executable"`
	Version    string `json:"version"`
	SHA256     string `json:"sha256"`
}

// RuntimeRequirements returns the flags used by the agy launch plan. A fresh
// value keeps package metadata immutable while allowing catalog callers to
// retain the returned slices safely.
func RuntimeRequirements() providercontract.RuntimeCapability {
	return providercontract.RuntimeCapability{
		RequiredFlags: []string{
			"--input-format", "--output-format", "--sandbox", "--mode", "--add-dir",
			"--print-timeout", "--conversation", "--dangerously-skip-permissions",
		},
	}
}

// interactiveRequirements returns the flags of the agy acp launch plan.
func interactiveRequirements() providercontract.RuntimeCapability {
	return providercontract.RuntimeCapability{
		HelpArgs:      []string{"acp"},
		RequiredFlags: []string{"--sandbox", "--add-dir", "--dangerously-skip-permissions"},
	}
}

func ForRequest(request taskspec.TaskRecord) providercontract.RuntimeCapability {
	if request.RequestedConfig.Interactive {
		return interactiveRequirements()
	}
	requirements := RuntimeRequirements()
	requirements.RequiredFlags = slices.Clone(requirements.RequiredFlags)
	if request.RequestedConfig.Model != "" {
		requirements.RequiredFlags = append(requirements.RequiredFlags, "--model")
	}
	if nativemode.ExplicitEffort(request.RequestedConfig.Effort) {
		requirements.RequiredFlags = append(requirements.RequiredFlags, "--effort")
	}
	return requirements
}

func Decode(facts providerfacts.InspectionFacts, located providercli.CLIInfo) (Identity, error) {
	if facts.Runtime == nil {
		return Identity{}, fmt.Errorf("%w: supervised runtime capability facts are unavailable", agycontract.ErrUnsupportedProfile)
	}
	observed := *facts.Runtime
	if observed.Executable != located.Path || observed.SHA256 != located.SHA256 {
		return Identity{}, fmt.Errorf("%w: runtime executable changed between discovery and launch", agycontract.ErrUnsupportedProfile)
	}
	return Identity{Executable: observed.Executable, Version: observed.Version, SHA256: observed.SHA256}, nil
}
