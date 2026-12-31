package antigravity

import (
	"fmt"

	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareSuccessorCandidate prepares a new exact-session continuation task
// from its predecessor's immutable record. The predecessor decides only what
// the continuation may be: its native or portable profile, its recorded
// approval, its static-admission policy, and its output predicate. The caller's
// current environment decides the launch: filtered values, derived roots,
// executable, and capability proof are those of a new task admitted there, and
// an invalid current environment fails instead of falling back to the saved
// one. A portable predecessor is reconstructed as PrepareExistingCandidate does.
// A native predecessor sealed under the auth2, auth3, print record or
// interactive revision continues under the current contract that the
// successor's own request needs, interactive or not, in the same conversation.
// The unproven base revision, portable records, and every other record keep the
// recorded predicate and cannot become interactive. The predecessor record is
// never modified.
func PrepareSuccessorCandidate(request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	native := providernative.HasNativeProfile(predecessor)
	known := native && isKnownOutputReference(request.Mode, predecessor.Predicate)
	if request.RequestedConfig.Interactive && !known {
		return providercandidate.ProfileCandidate{}, fmt.Errorf("%w: this Antigravity conversation cannot continue as an interactive task", providerpermission.ErrUnsupportedOption)
	}
	if !native {
		return PrepareExistingCandidate(request, predecessor, environment)
	}
	predicate := predecessor.Predicate
	if known {
		predicate = currentReference(request)
	}
	candidate, err := prepareSuccessorProfile(request, predecessor, environment)
	if err != nil {
		return candidate, err
	}
	return withRecordedPredicate(candidate, predicate), nil
}

// isKnownOutputReference reports whether reference is one of the exact revisions
// that record a conversation which a current contract can continue.
func isKnownOutputReference(mode string, reference predicateref.PredicateRef) bool {
	return reference.Equal(printstream.NewHistoricalCurrentPrintInterpreterForMode(mode).Reference()) ||
		reference.Equal(printstream.NewCurrentPrintInterpreterForMode(mode).Reference()) ||
		reference.Equal(printstream.NewHistoricalRecordPrintInterpreter(mode).Reference()) ||
		reference.Equal(printstream.NewRecordPrintInterpreter(mode).Reference()) ||
		reference.Equal(acpprotocol.Reference(mode))
}
