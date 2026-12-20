package taskdir

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

// An aggregate lifetime read whose later record fails its proof returns no
// records beside the uncertainty, though earlier records proved; a retry
// returns them all.
func TestLifetimeEvidenceReturnsNothingBesideALaterFailedProof(t *testing.T) {
	store, lifetime, _, _, wait := waitedControlLifetime(t)
	_, err := lifetime.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 2102, ProcessStart: "conflict-launch", PGID: 2102})
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)

	// The Wait and termination reads prove; the launch read's proof fails.
	store.SetFaultInjector(prooffixture.FailAfter(lifetime.control.dir, 2))
	evidence, err := lifetimeread.LoadEvidence(t.Context(), lifetime)
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(evidence, lifetimeclosure.LifetimeEvidence{}) {
		t.Fatalf("evidence beside a failed proof = %+v, %v; want none and uncertain durability", evidence, err)
	}

	evidence, err = lifetimeread.LoadEvidence(t.Context(), lifetime)
	if err != nil || !reflect.DeepEqual(evidence.WorkerWait, wait) || evidence.Termination == nil || len(evidence.Launches) != 1 {
		t.Fatalf("evidence after the proof recovered = %+v, %v", evidence, err)
	}
}

func TestReadOnlyEvidenceCannotPairNewClosureWithOldPublication(t *testing.T) {
	for _, publish := range []bool{false, true} {
		t.Run(map[bool]string{false: "sealed", true: "committed"}[publish], func(t *testing.T) { checkReadOnlyCompletionRace(t, publish) })
	}
}

func checkReadOnlyCompletionRace(t *testing.T, publish bool) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	registration := lifetimefixture.PrepareIntent(t, td, time.Time{})
	_, err = td.RecordLifetimeRegistrationContext(t.Context(), registration)
	testassert.Must(t, err)
	worker, err := td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 4242, ProcessStart: "readonly-completion-worker", BootID: registration.BootID})
	testassert.Must(t, err)
	workerDigest, err := td.LifetimeWorkerDigestContext(t.Context())
	testassert.Must(t, err)
	permit := executionfixture.Consume(t, td.PrepareStart)
	t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	testassert.Must(t, td.RecordStarted(0))
	testassert.Must(t, td.WriteRawFiles("answer", ""))
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	transitioned := false
	// Existing context checkpoints gate one normal writer transition after the
	// reader's entry check. This uses real durable writers, not timing or a fake
	// closure result: sealing/publication precedes the owner's native worker Wait.
	ctx := &lifetimeErrHookContext{Context: t.Context(), onErr: func(call int) {
		if call != 2 {
			return
		}
		transitioned = true
		_, writeErr := td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted)
		testassert.Must(t, writeErr)
		_, writeErr = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
		testassert.Must(t, writeErr)
		if publish {
			_, cleanupErr, finalizeErr := td.Finalize(predicateref.FixturePredicateRef())
			testassert.Must(t, cleanupErr)
			testassert.Must(t, finalizeErr)
		}
		testassert.Must(t, permit.Release())
		exit := 0
		_, writeErr = td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{WorkerSHA256: workerDigest, ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: &exit})
		testassert.Must(t, writeErr)
	}}
	evidence, err := reader.ReadTaskEvidence(ctx, td.TaskID)
	testassert.Must(t, err)
	if !transitioned {
		t.Fatal("completion transition was not exercised")
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence.Lifetime)
	testassert.Must(t, err)
	if closure.Closed() && (evidence.Inspection == nil || !evidence.Inspection.SealExists) {
		t.Fatal("new closed lifetime was paired with an older no-seal publication view")
	}
	if publish && (evidence.Inspection.Outcome == nil || evidence.Inspection.Publication != task.PublicationCommitted) {
		t.Fatal("publication committed before worker exit was lost")
	}
}
