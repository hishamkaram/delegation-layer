package guardianrun_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/linkfault"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"

	"github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestLifetimeGuardianTaskStoreAmbiguousWorkerWriteReachesStopConsumer(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := lifecyclefixture.NewAppTaskInStore(t, store, testsupport.TaskID, false, nil)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })

	fault := linkfault.New("worker.json")
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	deadline := time.Now().Add(time.Minute).UTC()
	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		lifetimerecord.LifetimeOwnerTask,
		deadline,
		td,
		func(ctx context.Context) (guardiansetup.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		nil,
	)

	fixture.Hello(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if runErr := fixture.WaitRun(t); runErr != nil {
		t.Fatalf("guardian with production task store: %v", runErr)
	}
	if !fault.DidFire() {
		t.Fatal("production task store did not exercise the ambiguous worker write")
	}
	worker, err := td.ReadLifetimeWorker()
	if err != nil {
		t.Fatal(err)
	}
	wait, err := td.ReadLifetimeWorkerWait()
	if err != nil {
		t.Fatal(err)
	}
	if worker.PID != 303 || wait.ChildPID != worker.PID || wait.WorkerSHA256 == "" ||
		wait.Result != lifetimerecord.LifetimeWorkerWaitSuccess {
		t.Fatalf("production task lifetime proof = worker %+v wait %+v", worker, wait)
	}
	ready, err := td.StopTerminationReady()
	if err != nil || !ready {
		t.Fatalf("task stop consumer = ready %t, err %v", ready, err)
	}
}

func TestLifetimeGuardianInspectionStoreAmbiguousWorkerWriteReachesAdmissionConsumer(t *testing.T) {
	created := time.Now().UTC()
	store, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(
		t,
		created,
		metarecord.RunnerOwnershipManaged,
		inspectioncontract.WorkerExitProofGuardianWaitV1,
	)
	start, err := operation.ClaimStart(created.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}

	fault := linkfault.New("lifetime-worker.json")
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	request := operation.Request()
	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		lifetimerecord.LifetimeOwnerInspection,
		operation.Deadline(),
		operation,
		func(ctx context.Context) (guardiansetup.Owner, error) {
			return operation.AcquireLifetimeOwner(ctx)
		},
		nil,
	)
	waitErr := errors.New("injected managed inspection worker failure")
	fixture.SetWorkerWaitError(waitErr)

	fixture.Hello(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if runErr := fixture.WaitRun(t); !errors.Is(runErr, waitErr) {
		t.Fatalf("guardian failure = %v, want worker failure", runErr)
	}
	if !fault.DidFire() {
		t.Fatal("production inspection store did not exercise the ambiguous worker write")
	}
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if err != nil || result != nil || succeeded {
		t.Fatalf("inspection consumer = result %#v, succeeded %t, err %v", result, succeeded, err)
	}
	facts, recorded, terminal, err := inspectionproof.RecordedInspectionFacts(t.Context(), operation)
	if !errors.Is(err, failure.ErrInspectionWorkerUnavailable) || !recorded || !terminal || facts != nil {
		t.Fatalf("admission consumer = facts %s, recorded %t, terminal %t, err %v", facts, recorded, terminal, err)
	}
}

// lifetimeContractBarrierFault fails the post-link directory barrier of one
// record a fixed number of times and counts the barriers that then succeed.
// Every later barrier waits for release, so the test observes the failed
// attempts before any recovery replay can succeed.
type lifetimeContractBarrierFault struct {
	faultfixture.BaseFaultInjector

	mu        sync.Mutex
	target    string
	failures  int
	succeeded int
	release   chan struct{}
	once      sync.Once
}

func (f *lifetimeContractBarrierFault) open() {
	f.once.Do(func() { close(f.release) })
}

func (f *lifetimeContractBarrierFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) != f.target {
		return nil
	}
	f.mu.Lock()
	if f.failures == 0 {
		f.mu.Unlock()
		<-f.release
		return nil
	}
	f.failures--
	f.mu.Unlock()
	return errors.New("injected post-link termination barrier failure")
}

func (f *lifetimeContractBarrierFault) OnAfterLinkDirBarrier(path string) error {
	if filepath.Base(path) == f.target {
		f.mu.Lock()
		f.succeeded++
		f.mu.Unlock()
	}
	return nil
}

func (f *lifetimeContractBarrierFault) counts() (remaining, succeeded int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failures, f.succeeded
}

// A termination record that became visible before its directory barrier
// failed is not durable. The guardian must not acknowledge close on that
// visibility alone: it replays the create-once writer, which repeats the
// barrier, and acknowledges only after a barrier succeeds (#251).
func TestLifetimeGuardianTaskStoreNeverAcknowledgesUnbarrieredTermination(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := lifecyclefixture.NewAppTaskInStore(t, store, testsupport.TaskID, false, nil)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })

	// The original write and its immediate replay both lose the barrier.
	fault := &lifetimeContractBarrierFault{target: "terminated.json", failures: 2, release: make(chan struct{})}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		lifetimerecord.LifetimeOwnerTask,
		time.Now().Add(time.Minute).UTC(),
		td,
		func(ctx context.Context) (guardiansetup.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		nil,
	)
	// Cleanup runs last-registered first: releasing the held barrier must
	// precede the fixture's wait for its guardian to exit.
	t.Cleanup(fault.open)

	fixture.Hello(t)
	if closeErr := fixture.CloseTaskResult(t); closeErr == nil {
		t.Fatal("guardian acknowledged close while termination had no successful barrier")
	}
	if remaining, succeeded := fault.counts(); remaining != 0 || succeeded != 0 {
		t.Fatalf("termination barrier faults remaining=%d succeeded=%d, want both attempts failed before close", remaining, succeeded)
	}
	fault.open()
	fixture.ReleaseWorker()
	runErr := fixture.WaitRun(t)
	if !errors.Is(runErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("guardian run = %v, want the reported uncertain termination durability", runErr)
	}
	if _, succeeded := fault.counts(); succeeded == 0 {
		t.Fatal("finalization released the scope without a successful termination barrier")
	}
	termination, err := td.ReadLifetimeTermination()
	if err != nil || !termination.ScopeEmpty {
		t.Fatalf("durable termination = %+v, %v", termination, err)
	}
	ready, err := td.StopTerminationReady()
	if err != nil || !ready {
		t.Fatalf("task stop consumer = ready %t, err %v", ready, err)
	}
}

// A different Wait winner that is already durable is kept, reported once as an
// invariant fault, and does not hold the scope or owner: the guardian still
// finalizes and the task's stop consumer proceeds (#253).
func TestLifetimeGuardianTaskStoreKeepsConflictingWaitWinner(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := lifecyclefixture.NewAppTaskInStore(t, store, testsupport.TaskID, false, nil)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		lifetimerecord.LifetimeOwnerTask,
		time.Now().Add(time.Minute).UTC(),
		td,
		func(ctx context.Context) (guardiansetup.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		nil,
	)

	fixture.Hello(t)
	worker, err := td.ReadLifetimeWorker()
	if err != nil {
		t.Fatal(err)
	}
	workerDigest, err := td.LifetimeWorkerDigest()
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 7
	winner, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitExitError,
		ExitCode:     &exitCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	runErr := fixture.WaitRun(t)
	if !errors.Is(runErr, task.ErrLifetimeRecordConflict) || !errors.Is(runErr, task.ErrInvariantFault) {
		t.Fatalf("guardian run = %v, want the reported Wait conflict", runErr)
	}
	kept, err := td.ReadLifetimeWorkerWait()
	if err != nil || !reflect.DeepEqual(kept, winner) {
		t.Fatalf("Wait winner = %+v, %v; want the unchanged earlier winner %+v", kept, err, winner)
	}
	ready, err := td.StopTerminationReady()
	if err != nil || !ready {
		t.Fatalf("task stop consumer = ready %t, err %v", ready, err)
	}
}
