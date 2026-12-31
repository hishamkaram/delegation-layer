package claude

import (
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	clhistorical "github.com/hishamkaram/delegation-layer/internal/provider/claude/legacy"
	clpolicy "github.com/hishamkaram/delegation-layer/internal/provider/claude/policy"
	clselection "github.com/hishamkaram/delegation-layer/internal/provider/claude/selection"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareSuccessorCandidate prepares a new exact-session continuation task.
// The predecessor's immutable record selects only compatibility: its record
// family, permission mode, predicate eligibility, and static-admission
// eligibility. The caller's environment alone selects the new launch values,
// writable roots, executable, and policy evidence; a predecessor environment
// is never a fallback. selection.SuccessorReference decides which predicate
// judges a native successor. A legacy native OAuth record
// derives a fresh policy proof from the caller's inspection instead of
// retaining the predecessor's. The predecessor record is never modified.
//
// An interactive turn always takes the current profile. An earlier predicate
// judges the predecessor's protocol, which the new turn does not speak.
func PrepareSuccessorCandidate(request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	if request.RequestedConfig.Interactive {
		return PrepareCandidate(request, environment)
	}
	if providernative.HasNativeProfile(predecessor) {
		return prepareNativeSuccessorCandidate(request, predecessor, environment)
	}
	if clpolicy.HasLegacyNativePolicy(predecessor) {
		return clhistorical.OAuth(request, predecessor.Predicate, environment)
	}
	return clhistorical.Portable(request, predecessor.Predicate, environment)
}

// prepareNativeSuccessorCandidate keeps the recorded permission mode and
// predicate rules of existing reconstruction and prepares the launch from the
// caller's environment without recorded environment or root overrides, so the
// native builder applies its validation for the retained permission mode.
func prepareNativeSuccessorCandidate(request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	options, err := clselection.Recorded(request, predecessor)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	options.PredicateReference = clselection.SuccessorReference(request, options.PredicateReference)
	return prepareNativeCandidateWithContract(request, environment, nil, nil, options, predecessor.RuntimePreflightSHA256 != "")
}
