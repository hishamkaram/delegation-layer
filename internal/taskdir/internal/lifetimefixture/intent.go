package lifetimefixture

import (
	"context"
	"testing"
	"time"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

type IntentWriter interface {
	RecordLifetimeIntentContext(context.Context, lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error)
}

// PrepareIntent binds registration to the deadline supplied to a control lifetime.
// Task fixtures have no prior control identity, so they use a fresh deadline.
func PrepareIntent(t *testing.T, records IntentWriter, bound time.Time) lifetimefacts.LifetimeRegistrationFacts {
	t.Helper()
	deadline := time.Now().UTC().Add(time.Hour)
	if !bound.IsZero() {
		deadline = bound
	}
	_, err := records.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "completion-plan", BootID: "completion-boot", Deadline: deadline})
	testassert.Must(t, err)
	return lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "completion-scope", BootID: "completion-boot", Deadline: deadline}
}
