package selection

import (
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// isUpgradableOutputReference reports whether reference is an exact print
// predicate whose interpretation the current predicate for mode corrects: the
// pre-attribution revision, the retained unscoped attribution revision, the
// scoped strict-wire revision, the principal-only advisory revision, and the
// projection revision sealed before failed-request classification, and the
// follow-up revision sealed before authentication diagnosis, each of the same mode.
func IsUpgradableOutputReference(mode string, reference predicateref.PredicateRef) bool {
	return reference.Equal(clcontract.FollowUpReference(mode)) || reference.Equal(clcontract.ProjectionReference(mode)) || reference.Equal(clcontract.AdvisoryReference(mode)) || reference.Equal(clcontract.PreAttributionReferenceForMode(mode)) || clcontract.IsUnscopedReference(mode, reference) || reference.Equal(clcontract.ScopedReference(mode))
}
