package taskfixture

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func SeedClosure(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	ctx := transferbudget.Context(t)
	owner, err := td.AcquireLifetimeOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	facts := lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "remote-capture-fixture", BootID: "remote-fixture-boot", Deadline: time.Now().Add(time.Minute).UTC()}
	if _, err = td.RecordLifetimeIntentContext(ctx, facts); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeWorkerAbsenceContext(ctx, lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID); err != nil {
		t.Fatal(err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
}
