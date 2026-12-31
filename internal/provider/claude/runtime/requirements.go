package runtime

import (
	"slices"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// RuntimeRequirements returns the flags used by the native Claude launch
// plan. It returns a fresh slice so package metadata remains immutable.
func RuntimeRequirements() providercontract.RuntimeCapability {
	return providercontract.RuntimeCapability{
		// Claude's non-TTY help output is intentionally truncated by recent
		// releases. Probe the stable print entry point here; the complete
		// launch argv remains validated by the provider process itself.
		RequiredFlags: []string{"--print"},
	}
}

func ForRequest(request taskspec.TaskRecord) providercontract.RuntimeCapability {
	return RuntimeRequirements()
}

// runtimeRequirementsForPredicate keeps the admitted probe attached to its
// native predicate. Only references created with the relaxed probe use the
// current stable flag set; older references retain their original check. The
// frozen advisory print and interactive revisions and the frozen projection
// print revisions were admitted with the relaxed probe. Probe eligibility is
// independent of recovery: none is a recheck source.
func ForPredicate(request taskspec.TaskRecord, reference predicateref.PredicateRef) providercontract.RuntimeCapability {
	if reference.Equal(clcontract.FollowUpReference(request.Mode)) || reference.Equal(clcontract.FollowUpInteractionReference(request.Mode)) || reference.Equal(clcontract.ReferenceForMode(request.Mode)) || reference.Equal(clcontract.ProjectionReference(request.Mode)) || reference.Equal(clcontract.AdvisoryReference(request.Mode)) ||
		reference.Equal(clcontract.ScopedReference(request.Mode)) || reference.Equal(clcontract.PreAttributionReferenceForMode(request.Mode)) ||
		clcontract.IsUnscopedReference(request.Mode, reference) || reference.Equal(clcontract.InteractionReference(request.Mode)) || reference.Equal(clcontract.AuthenticationInteractionReference(request.Mode)) || reference.Equal(clcontract.AdvisoryInteractionReference(request.Mode)) ||
		reference.Equal(clcontract.ScopedInteractionReference(request.Mode)) ||
		reference.Equal(clcontract.UnscopedInteractionReference(request.Mode)) || reference.Equal(clcontract.PreAttributionInteractionReference(request.Mode)) {
		return ForRequest(request)
	}
	return historicalNativeRuntimeRequirementsForRequest(request)
}

func historicalNativeRuntimeRequirementsForRequest(request taskspec.TaskRecord) providercontract.RuntimeCapability {
	requirements := providercontract.RuntimeCapability{
		RequiredFlags: []string{
			"--print", "--input-format", "--output-format", "--verbose", "--permission-mode",
			"--permission-prompts", "--resume", "--session-id",
		},
	}
	return appendModelRuntimeFlags(requirements, request)
}

// legacyRuntimeRequirements preserves the exact capability probe used by
// historical Claude profiles. It is intentionally separate from the native
// admission requirements above.
func legacyRuntimeRequirements() providercontract.RuntimeCapability {
	return providercontract.RuntimeCapability{
		RequiredFlags: []string{
			"--print", "--input-format", "--output-format", "--verbose", "--safe-mode", "--restricted",
			"--tools", "--disallowedTools", "--strict-mcp-config", "--mcp-config", "--settings", "--permission-mode",
			"--permission-prompts", "--disable-slash-commands", "--no-chrome", "--resume", "--session-id",
		},
	}
}

func ForLegacyRequest(request taskspec.TaskRecord) providercontract.RuntimeCapability {
	return appendModelRuntimeFlags(legacyRuntimeRequirements(), request)
}

func appendModelRuntimeFlags(requirements providercontract.RuntimeCapability, request taskspec.TaskRecord) providercontract.RuntimeCapability {
	requirements.RequiredFlags = slices.Clone(requirements.RequiredFlags)
	if request.RequestedConfig.Model != "" {
		requirements.RequiredFlags = append(requirements.RequiredFlags, "--model")
	}
	if effort := request.RequestedConfig.Effort; effort != "" && effort != "default" {
		requirements.RequiredFlags = append(requirements.RequiredFlags, "--effort")
	}
	return requirements
}
