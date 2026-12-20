package pi

import (
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareSuccessorCandidate prepares a new exact-session continuation task.
// The predecessor's immutable record selects only compatibility: the launch
// profile, the recorded output predicate, and static-admission eligibility.
// The caller's environment is the successor's launch environment, so its
// filtered values, derived roots, session directory, capability proof, and
// executable lookup never inherit the predecessor's saved ones; an invalid
// caller environment fails rather than falling back to the record. A
// predecessor admitted under the prior fresh-default revision of its mode
// shares the current launch contract, so its successor is interpreted by the
// current native-outcome policy. Every other record keeps its recorded
// predicate and launch profile. The predecessor record is never modified.
func PrepareSuccessorCandidate(request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	if providernative.HasNativeProfile(predecessor) && predecessor.Predicate.Equal(picontract.PriorReferenceForMode(request.Mode)) {
		predecessor.Predicate = picontract.ReferenceForMode(request.Mode)
	}
	profile := recordedProfile(predecessor)
	return prepareCandidate(request, profile, predecessor.Predicate, environment, environment, retainsStaticAdmission(predecessor, profile))
}
