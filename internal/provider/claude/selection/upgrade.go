package selection

import (
	"slices"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// SuccessorReference returns the predicate that judges a new turn continuing
// a native task recorded under reference. An ordinary turn after an
// interactive task takes the current print predicate, because an interactive
// one describes only the predecessor's protocol. A correctable print
// predicate also moves to the current one. Every other reference is kept.
func SuccessorReference(request taskspec.TaskRecord, reference predicateref.PredicateRef) predicateref.PredicateRef {
	leavesInteractive := !request.RequestedConfig.Interactive && slices.ContainsFunc(interactiveReferences(request.Mode), reference.Equal)
	if leavesInteractive || isUpgradableOutputReference(request.Mode, reference) {
		return clcontract.ReferenceForMode(request.Mode)
	}
	return reference
}

// isUpgradableOutputReference reports whether reference is an exact print
// predicate whose interpretation the current predicate for mode corrects: the
// pre-attribution revision, the retained unscoped attribution revision, the
// scoped strict-wire revision, the principal-only advisory revision, and the
// projection revision sealed before failed-request classification, and the
// follow-up revision sealed before authentication diagnosis, each of the same mode.
func isUpgradableOutputReference(mode string, reference predicateref.PredicateRef) bool {
	return reference.Equal(clcontract.FollowUpReference(mode)) || reference.Equal(clcontract.ProjectionReference(mode)) || reference.Equal(clcontract.AdvisoryReference(mode)) || reference.Equal(clcontract.PreAttributionReferenceForMode(mode)) || clcontract.IsUnscopedReference(mode, reference) || reference.Equal(clcontract.ScopedReference(mode))
}
