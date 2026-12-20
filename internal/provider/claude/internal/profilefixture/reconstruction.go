package profilefixture

import (
	"slices"
	"testing"

	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func RequireRebuiltHistoricalProfile(t *testing.T, reference predicateref.PredicateRef, current, rebuilt providerprofile.PreparedProfile) {
	t.Helper()
	if !rebuilt.Plan.Predicate.Equal(reference) ||
		!slices.Equal(current.Plan.Arguments, rebuilt.Plan.Arguments) ||
		!effectivepolicy.CompareEffectiveConfigs(current.Effective, rebuilt.Effective) {
		t.Fatalf("predicate or launch contract changed: current=%+v rebuilt=%+v", current.Plan.Predicate, rebuilt.Plan.Predicate)
	}
}
