package capability

import (
	"slices"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
)

// RuntimeCapabilityFor derives observations without claiming live acceptance.
func RuntimeCapabilityFor(candidate providercandidate.ProfileCandidate, profile providerprofile.PreparedProfile) *RuntimeCapabilityEvidence {
	if candidate.Inspection == nil || candidate.Inspection.Runtime == nil || profile.RuntimePreflightSHA256 != "" {
		return nil
	}
	runtime := candidate.Inspection.Runtime
	return &RuntimeCapabilityEvidence{Version: profile.ObservedVersion, ExecutableSHA256: runtime.ExecutableSHA256, HelpArgs: slices.Clone(runtime.HelpArgs), RequiredFlags: slices.Clone(runtime.RequiredFlags)}
}
