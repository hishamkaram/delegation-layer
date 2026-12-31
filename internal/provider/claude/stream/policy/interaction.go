package policy

import (
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// Interaction selects the live completion reducer from the
// admitted interactive predicate; frozen revisions keep their recorded policy.
func Interaction(mode string, reference predicateref.PredicateRef) Completion {
	switch {
	case reference.Equal(clcontract.InteractionReference(mode)):
		return Guidance
	case reference.Equal(clcontract.AuthenticationInteractionReference(mode)):
		return Authentication
	case reference.Equal(clcontract.FollowUpInteractionReference(mode)):
		return FollowUp
	case reference.Equal(clcontract.AdvisoryInteractionReference(mode)):
		return Advisory
	case reference.Equal(clcontract.ScopedInteractionReference(mode)):
		return Scoped
	case reference.Equal(clcontract.UnscopedInteractionReference(mode)):
		return Unscoped
	default:
		return Single
	}
}
