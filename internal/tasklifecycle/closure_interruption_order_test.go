package tasklifecycle

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// finishingRunner reads closure evidence through the task but, the first time
// the observer reads it, first lets the runner seal, publish and exit and the
// guardian close the lifetime: the interleaving of an independent runner that
// finishes while an observer is between its two reads.
type finishingRunner struct {
	*taskdir.TaskDir
	finish func()
}

func (r *finishingRunner) ReadLifetimeWorkerWaitContext(ctx context.Context) (*task.LifetimeWorkerWaitRecord, error) {
	if r.finish != nil {
		finish := r.finish
		r.finish = nil
		finish()
	}
	return r.TaskDir.ReadLifetimeWorkerWaitContext(ctx)
}

// A runner that publishes and is then closed while the observer is between
// its publication and closure reads finished normally; the published outcome
// wins, never an interruption.
func TestClosureInterruptionReadsPublicationAfterClosure(t *testing.T) {
	_, td, _ := testsupport.NewAppTestTask(t, false)
	testsupport.RecordRecoverableLifetime(t, td, closureOrderBoot)
	records := &finishingRunner{TaskDir: td, finish: func() {
		publishAndCloseRunner(t, td)
	}}

	_, interrupted, err := closureInterruptionFrom(t.Context(), td, records)
	if err != nil {
		t.Fatal(err)
	}
	if interrupted {
		t.Fatal("a turn that published before its lifetime closed was classified as interrupted")
	}
	if inspection, inspectErr := td.InspectContext(t.Context()); inspectErr != nil || !inspection.OutcomeExists {
		t.Fatalf("fixture did not publish: %+v %v", inspection, inspectErr)
	}
}

// A closed lifetime with no seal or outcome is still a genuine interruption.
func TestClosureInterruptionKeepsUnsealedClosure(t *testing.T) {
	_, td, _ := testsupport.NewAppTestTask(t, false)
	testsupport.RecordRecoverableLifetime(t, td, closureOrderBoot)
	closeRunnerLifetime(t, td)

	_, interrupted, err := closureInterruptionFrom(t.Context(), td, td)
	if err != nil || !interrupted {
		t.Fatalf("unsealed closed lifetime: interrupted=%t err=%v", interrupted, err)
	}
}

func publishAndCloseRunner(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []func() error{permit.Consume, func() error { return td.RecordStarted(0) }, func() error { return td.WriteRawFiles("answer\n", "") }} {
		if err = step(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = td.Seal(task.InvocationStarted, 0, "", task.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err = CollectAttemptContext(t.Context(), td, task.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	closeRunnerLifetime(t, td)
}

const closureOrderBoot = "closure-order-test-boot"

// closeRunnerLifetime records the guardian's normal completion closure for
// the open lifetime RecordRecoverableLifetime registered before the start.
func closeRunnerLifetime(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	owner, err := td.AcquireLifetimeOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	worker, err := td.ReadLifetimeWorkerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data, err := task.MarshalCanonical(worker)
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 0
	if _, err = td.RecordLifetimeWorkerWaitContext(t.Context(), taskdir.LifetimeWorkerWaitFacts{WorkerSHA256: task.ComputeSHA256(data), ChildPID: worker.PID, Result: task.LifetimeWorkerWaitSuccess, ExitCode: &exitCode}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeTerminationContext(t.Context(), task.LifetimeTerminationCompleted); err != nil {
		t.Fatal(err)
	}
}
