package stream

import (
	"testing"

	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func liveCompletionPolicy(live *claudeInteraction) clpolicyversion.Completion {
	switch attribution := live.state.attribution; {
	case attribution == nil:
		return clpolicyversion.Single
	case attribution.advisory:
		return clpolicyversion.Advisory
	case attribution.scoped:
		return clpolicyversion.Scoped
	default:
		return clpolicyversion.Unscoped
	}
}

func RequireLiveCompletionPolicy(t *testing.T, profile providerprofile.PreparedProfile, want clpolicyversion.Completion) {
	t.Helper()
	if profile.Interaction == nil {
		t.Fatal("interactive profile has no live protocol")
	}
	protocol, err := profile.Interaction(tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	live, ok := protocol.(*claudeInteraction)
	if !ok {
		t.Fatal("wrong live protocol")
	}
	if got := liveCompletionPolicy(live); got != want {
		t.Fatalf("%s live completion policy=%d want %d", profile.Plan.Predicate.Version, got, want)
	}
}
