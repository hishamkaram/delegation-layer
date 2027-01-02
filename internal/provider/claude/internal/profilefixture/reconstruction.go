package profilefixture

import (
	"slices"
	"testing"

	clguidance "github.com/hishamkaram/delegation-layer/internal/provider/claude/guidance"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// RequireRebuiltHistoricalProfile requires the arguments of a retained
// revision to be the current ones without the guidance arguments, which only
// the current interactive revision launches with.
func RequireRebuiltHistoricalProfile(t *testing.T, reference predicateref.PredicateRef, current, rebuilt providerprofile.PreparedProfile) {
	t.Helper()
	wantArguments := slices.Clone(current.Plan.Arguments)
	if at := slices.Index(wantArguments, "--replay-user-messages"); at >= 0 {
		if !slices.Equal(wantArguments[at+1:at+5], []string{"--append-system-prompt", clguidance.SystemPrompt, "--disallowedTools", "EnterPlanMode,ExitPlanMode"}) {
			t.Fatalf("guidance arguments changed: %q", wantArguments)
		}
		wantArguments = slices.Delete(wantArguments, at, at+5)
	}
	if !rebuilt.Plan.Predicate.Equal(reference) ||
		!slices.Equal(wantArguments, rebuilt.Plan.Arguments) ||
		!effectivepolicy.CompareEffectiveConfigs(current.Effective, rebuilt.Effective) {
		t.Fatalf("predicate or launch contract changed: current=%+v rebuilt=%+v", current.Plan.Predicate, rebuilt.Plan.Predicate)
	}
}
