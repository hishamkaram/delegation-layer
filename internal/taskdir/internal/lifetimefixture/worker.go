package lifetimefixture

import (
	"testing"
	"time"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

type registrationWriter interface {
	RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error)
	RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error)
}

type workerWriter interface {
	registrationWriter
	RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts) (*lifetimerecord.LifetimeWorkerRecord, error)
	LifetimeWorkerDigest() (string, error)
}

func Intent(t *testing.T, td registrationWriter, facts lifetimefacts.LifetimeIntentFacts) {
	t.Helper()
	_, err := td.RecordLifetimeIntent(facts)
	testassert.Must(t, err)
}

func Registration(t *testing.T, td registrationWriter, facts lifetimefacts.LifetimeRegistrationFacts) {
	t.Helper()
	_, err := td.RecordLifetimeRegistration(facts)
	testassert.Must(t, err)
}

// AwaitingWait records the registration and, when requested, the worker identity
// against which a subsequent Wait must be validated.
func AwaitingWait(t *testing.T, td workerWriter, scopeKind, assurance string, withWorker bool) (*lifetimerecord.LifetimeWorkerRecord, string) {
	t.Helper()
	deadline := time.Date(2026, time.October, 11, 12, 0, 0, 0, time.UTC)
	Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: scopeKind,
		Assurance: assurance,
		ScopePlan: "lifetime-worker-wait-plan",
		BootID:    "lifetime-worker-wait-boot",
		Deadline:  deadline,
	})
	Registration(t, td, lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: scopeKind,
		Assurance: assurance,
		ScopeID:   "lifetime-worker-wait-scope",
		BootID:    "lifetime-worker-wait-boot",
		Deadline:  deadline,
	})
	if !withWorker {
		return nil, ""
	}
	worker, err := td.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{
		PID:          123,
		ProcessStart: "lifetime-worker-wait-start",
		BootID:       "lifetime-worker-wait-boot",
	})
	testassert.Must(t, err)
	digest, err := td.LifetimeWorkerDigest()
	testassert.Must(t, err)
	return worker, digest
}
