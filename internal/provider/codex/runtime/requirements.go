package runtime

import (
	"slices"

	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// RuntimeRequirements returns the command and flags used by the Codex launch
// plan. It returns fresh slices so package metadata remains immutable.
func RuntimeRequirements() providercontract.RuntimeCapability {
	return NativeRuntimeRequirements(true)
}

func NativeRuntimeRequirements(skipGitCheck bool) providercontract.RuntimeCapability {
	requirements := providercontract.RuntimeCapability{
		HelpArgs: []string{"exec"},
		RequiredFlags: []string{
			"-c", "--sandbox", "--cd",
			"--output-last-message", "--json", "--color",
		},
	}
	if skipGitCheck {
		requirements.RequiredFlags = append(requirements.RequiredFlags, "--skip-git-repo-check")
	}
	return requirements
}

func RuntimeRequirementsForRequest(request taskspec.TaskRecord, requirements providercontract.RuntimeCapability) providercontract.RuntimeCapability {
	requirements.RequiredFlags = slices.Clone(requirements.RequiredFlags)
	if request.RequestedConfig.Model != "" {
		requirements.RequiredFlags = append(requirements.RequiredFlags, "--model")
	}
	return requirements
}

func ReviewRuntimeRequirementsForRequest(request taskspec.TaskRecord) providercontract.RuntimeCapability {
	requirements := providercontract.RuntimeCapability{
		HelpArgs: []string{"exec", "review"},
		RequiredFlags: []string{
			"-c", "--json", "--ephemeral",
		},
	}
	target := request.RequestedConfig.ReviewTarget
	if target != nil {
		switch target.Kind {
		case reviewtarget.ReviewTargetUncommitted:
			requirements.RequiredFlags = append(requirements.RequiredFlags, "--uncommitted")
		case reviewtarget.ReviewTargetBase:
			requirements.RequiredFlags = append(requirements.RequiredFlags, "--base")
		case reviewtarget.ReviewTargetCommit:
			requirements.RequiredFlags = append(requirements.RequiredFlags, "--commit")
		}
	}
	if request.RequestedConfig.Model != "" {
		requirements.RequiredFlags = append(requirements.RequiredFlags, "--model")
	}
	return requirements
}

func LegacyRuntimeRequirements() providercontract.RuntimeCapability {
	return providercontract.RuntimeCapability{
		HelpArgs: []string{"exec"},
		RequiredFlags: []string{
			"-c", "--strict-config", "--sandbox", "--cd", "--ignore-user-config", "--ignore-rules",
			"--output-last-message", "--json", "--color",
		},
	}
}

func ResolveExecutable(environment []string) (providercli.CLIInfo, error) {
	// Preparation only locates the executable. Supervised runtime inspection
	// checks help output and required flags after admission.
	info, err := providercli.LocateCLI("codex", environment)
	if err != nil {
		return providercli.CLIInfo{}, prooferr.WithClass(cxcontract.ErrUnsupportedProfile, err)
	}
	return info, nil
}
