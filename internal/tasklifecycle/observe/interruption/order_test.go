package interruption

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

// finishingRunner reads closure evidence through the task but, the first time
// the observer reads it, first lets the runner seal, publish and exit and the
// guardian close the lifetime: the interleaving of an independent runner that
// finishes while an observer is between its two reads.
type finishingRunner struct {
	*taskdir.TaskDir
	finish func()
}

func (r *finishingRunner) ReadLifetimeWorkerWaitContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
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
	lifetimefixture.RecordRecoverableLifetime(t, td, lifetimefixture.ClosureOrderBoot)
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
	lifetimefixture.RecordRecoverableLifetime(t, td, lifetimefixture.ClosureOrderBoot)
	lifetimefixture.CloseRunnerLifetime(t, td)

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
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	if _, cleanupErr, collectErr := td.CollectReportContext(t.Context(), predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatal(errors.Join(cleanupErr, collectErr))
	}
	lifetimefixture.CloseRunnerLifetime(t, td)
}
