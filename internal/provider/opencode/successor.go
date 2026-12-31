package opencode

import (
	"fmt"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp"
	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareSuccessorCandidate prepares a new exact-session continuation task
// from its predecessor's immutable record. The record decides only
// compatibility: its launch dialect, registered predicate and capability
// eligibility. The caller's environment selects everything else the
// successor launches with: the executable, the filtered launch values, the
// derived writable roots and the capability proof. The predecessor's saved
// environment and roots are never read, and an unusable caller environment
// is refused rather than replaced by them.
//
// A predecessor admitted under a native run dialect continues through ACP:
// the successor resumes the same recorded session under the ACP launch,
// capability and current output contracts. An ACP predecessor whose recorded
// predicate is exactly a registered ACP revision of its mode keeps its
// recorded capability eligibility, and its successor uses the current ACP
// output contract. The successor's own request decides whether that is the
// ordinary or the interactive one. A pure-mode predecessor keeps the pure-mode
// profile and its recorded predicate and cannot become interactive, and an ACP record with any other predicate or an unknown
// profile revision is refused exactly like PrepareExistingCandidate. The
// predecessor record is never modified, and no path falls back to a new
// session or a run launch.
func PrepareSuccessorCandidate(request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	dialect, err := oclaunch.ForRecord(predecessor)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	current := acpprotocol.CurrentReference(request.Mode, request.RequestedConfig.Interactive)
	if dialect == oclaunch.ACP && acpprotocol.KnownReference(request.Mode, predecessor.Predicate) {
		return prepareCandidate(request, environment, oclaunch.ACP, nil, current, predecessor.RuntimePreflightSHA256 != "")
	}
	if dialect.NativeRun() {
		if request.PriorSession == nil {
			return providercandidate.ProfileCandidate{}, fmt.Errorf("%w: an OpenCode successor requires the exact recorded session", nativemode.ErrUnsupportedProfile)
		}
		return prepareCandidate(request, environment, oclaunch.ACP, nil, current, true)
	}
	reference, err := dialect.RecordedPredicate(request.Mode, predecessor.Predicate)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return prepareCandidate(request, environment, dialect, nil, reference, false)
}
