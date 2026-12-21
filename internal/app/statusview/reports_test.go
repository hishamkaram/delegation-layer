package statusview_test

import (
	"errors"
	"testing"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/proofcounter"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskreadiness "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"
	tasksuperroute "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	tasktaskstatus "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskstatus"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// Status and the passive evidence read report a closed task, published or
// not, without a single durability proof.
func TestReportsOfAClosedTaskIssueNoDurabilityProof(t *testing.T) {
	for _, published := range []bool{false, true} {
		store, td, req := lifecyclefixture.NewAppTestTask(t, true)
		t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
		custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationCompleted)
		if published {
			if _, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef()); errors.Join(cleanupErr, err) != nil {
				t.Fatal(errors.Join(cleanupErr, err))
			}
		}
		catalog := nativecatalog.New()
		counter := &proofcounter.Counter{}
		store.SetFaultInjector(counter)
		if _, err := tasktaskstatus.Status(store, td, tasksuperroute.SupervisorOptions{}, "", catalog); err != nil {
			t.Fatalf("status of a closed task (published=%t) = %v", published, err)
		}
		reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
		if err != nil {
			t.Fatal(err)
		}
		reader.SetFaultInjector(counter)
		_, _, err = taskreadiness.ReadPassiveTaskObservation(t.Context(), reader, req.TaskID)
		if err = errors.Join(err, reader.Close()); err != nil {
			t.Fatalf("passive observation of a closed task (published=%t) = %v", published, err)
		}
		store.SetFaultInjector(nil)
		if len(counter.Paths()) != 0 {
			t.Fatalf("reports of a closed task (published=%t) issued proofs %v; want none", published, counter.Paths())
		}
	}
}
