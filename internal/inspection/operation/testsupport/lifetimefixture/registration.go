package lifetimefixture

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func Facts(deadline time.Time) lifetimefacts.LifetimeRegistrationFacts {
	return lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "inspection-process-group",
		BootID:    "inspection-boot",
		Deadline:  deadline,
	}
}

type Registrar interface {
	RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error)
	RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error)
}

func Register(t *testing.T, op Registrar, facts lifetimefacts.LifetimeRegistrationFacts) *lifetimerecord.LifetimeRegistrationRecord {
	t.Helper()
	_, err := op.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: facts.ScopeKind,
		Assurance: facts.Assurance,
		ScopePlan: "inspection-scope-plan-v1",
		BootID:    facts.BootID,
		Deadline:  facts.Deadline,
	})
	opfixture.Must(t, err)
	registration, err := op.RecordLifetimeRegistration(facts)
	opfixture.Must(t, err)
	return registration
}
