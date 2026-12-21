package scheduleresult

import (
	"errors"
	"testing"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/proofcounter"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefault"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// The scheduler stores a task's verdict once and never reads it again, so the
// verdict is returned only after the records behind it are proven durable. A
// task with no verdict yet is read without any proof.
func TestSchedulerResultProvesTheRecordsBehindAVerdict(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationCompleted)
	occurrence := scheduleoccurrence.Occurrence{TaskID: req.TaskID}
	read := func(fault taskdir.FaultInjector) (scheduleoccurrence.ResultFact, error) {
		reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
		if err != nil {
			t.Fatal(err)
		}
		reader.SetFaultInjector(fault)
		fact, err := Read(t.Context(), reader, occurrence)
		return fact, errors.Join(err, reader.Close())
	}

	pending := &proofcounter.Counter{}
	if fact, err := read(pending); err != nil || fact.Verdict != "unknown" || len(pending.Paths()) != 0 {
		t.Fatalf("result before publication = %+v, %v with proofs %v; want unknown and no proof", fact, err, pending.Paths())
	}
	if _, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef()); errors.Join(cleanupErr, err) != nil {
		t.Fatal(errors.Join(cleanupErr, err))
	}
	if fact, err := read(schedulefault.Directory(td.Dir)); !errors.Is(err, prooferr.ErrUncertainDurability) || fact.Verdict != "unknown" {
		t.Fatalf("result over an unproven outcome = %+v, %v; want unknown and uncertain durability", fact, err)
	}
	if fact, err := read(nil); err != nil || fact.Verdict != "committed" {
		t.Fatalf("result after the proof succeeds = %+v, %v; want committed", fact, err)
	}
}
