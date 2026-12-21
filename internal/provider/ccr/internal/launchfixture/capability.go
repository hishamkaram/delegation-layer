package launchfixture

import (
	"errors"
	"slices"
	"testing"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	providerrefusal "github.com/hishamkaram/delegation-layer/internal/provider/refusal"
)

// requireOppositeRouteCapability finalizes candidate with the route
// capability opposite to its recorded launch. A route-preserving launch
// refuses the removed flag as an unavailable profile whose whole cause is
// that capability; a modeled launch keeps its recorded predicate and argv on
// a CLI that has gained the flag.
func RequireOppositeRouteCapability(t *testing.T, label string, candidate providercandidate.ProfileCandidate, recorded providerprofile.PreparedProfile, route bool) {
	t.Helper()
	changed, err := candidate.Finalize(RouteFacts(t, candidate, !route), time.Now())
	if route {
		if !errors.Is(err, providercontract.ErrProfileUnavailable) || !providerrefusal.NativeCapabilityUnavailable(err) {
			t.Fatalf("%s removed route capability error=%v, want an unavailable required capability", label, err)
		}
		return
	}
	if err != nil || !changed.Plan.Predicate.Equal(recorded.Plan.Predicate) || !slices.Equal(changed.Plan.Arguments, recorded.Plan.Arguments) ||
		slices.Contains(changed.Plan.Arguments, "--resume-route") {
		t.Fatalf("%s added route capability changed the modeled launch: %+v %q err=%v (recorded %+v %q)",
			label, changed.Plan.Predicate, changed.Plan.Arguments, err, recorded.Plan.Predicate, recorded.Plan.Arguments)
	}
}
