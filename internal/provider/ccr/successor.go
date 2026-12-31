package ccr

import (
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	ccrcontinuation "github.com/hishamkaram/delegation-layer/internal/provider/ccr/continuation"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareSuccessorCandidate prepares a new exact-session continuation task.
// The predecessor's immutable record selects only compatibility: its
// recorded-environment eligibility and its predicate, which fixes the launch
// shape (the retained CCR route or the explicit model and provider-only auth)
// and the inspection contract. The caller's environment alone selects the
// executable, the filtered launch values, the writable roots, and the runtime
// inspection; a predecessor environment or root is never a fallback. A
// credential-aware v4, v5, or v6 predecessor, or the read-only projection v7
// predecessor, continues under the current v7 predicate of the same launch
// shape; every other record keeps its recorded
// predicate. A turn that is interactive, or follows an interactive one, takes
// the current predicate of its own mode of use with the recorded launch shape.
// The predecessor record is never modified.
func PrepareSuccessorCandidate(request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	if !predecessor.EnvironmentRecorded {
		return providercandidate.ProfileCandidate{}, taskfault.ErrIdentityMismatch
	}
	return prepare(request, environment, environment, nil, ccrcontinuation.SuccessorReference(request, predecessor.Predicate))
}
