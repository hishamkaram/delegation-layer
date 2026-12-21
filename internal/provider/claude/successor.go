package claude

import (
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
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
// is never a fallback. A native print predecessor sealed under an exact
// revision that selection.IsUpgradableOutputReference lists continues under the current
// predicate for its mode; every other record keeps its recorded predicate. A legacy native OAuth record
// derives a fresh policy proof from the caller's inspection instead of
// retaining the predecessor's. The predecessor record is never modified.
func PrepareSuccessorCandidate(request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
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
	if clselection.IsUpgradableOutputReference(request.Mode, options.PredicateReference) {
		options.PredicateReference = clcontract.ReferenceForMode(request.Mode)
	}
	return prepareNativeCandidateWithContract(request, environment, nil, nil, options, predecessor.RuntimePreflightSHA256 != "")
}
