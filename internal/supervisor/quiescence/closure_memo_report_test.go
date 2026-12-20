package quiescence

import (
	"bytes"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	lifecyclefixturebudgetfixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	lifecyclefixturelifetimefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

type closureMemoLinkFailure struct{ faultfixture.BaseFaultInjector }

func (*closureMemoLinkFailure) OnLink(_, destination string) error {
	if name := filepath.Base(destination); strings.HasPrefix(name, "closure-verified.v") && strings.HasSuffix(name, ".json") {
		return errors.New("fixture memo link failure")
	}
	return nil
}

// A recording owner whose closure memo cannot be written keeps the proven
// closure and reports the lost acceleration instead of dropping it silently.
func TestRecordingOwnerReportsClosureMemoFailure(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
	closeTestLifetime(t, td)
	store.SetFaultInjector(&closureMemoLinkFailure{})
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })
	if err := inspectRuntimeTask(t.Context(), store, td.TaskID, false, supervisorref.SupervisorRef{}, nil, scanread.Record); err != nil {
		t.Fatalf("memo failure replaced proven closure: %v", err)
	}
	if report := logged.String(); !strings.Contains(report, td.TaskID) || !strings.Contains(report, "closure memo not confirmed") || !strings.Contains(report, "fixture memo link failure") {
		t.Fatalf("memo failure was not reported: %q", report)
	}
}

type closureVerificationFailure struct{ faultfixture.BaseFaultInjector }

var errClosureVerificationFixture = errors.New("fixture closure verification failure")

func (*closureVerificationFailure) OnConnectorVerificationBarrier(string) error {
	return errClosureVerificationFixture
}

func closureMemos(t *testing.T, td *taskdir.TaskDir) []string {
	t.Helper()
	memos, err := filepath.Glob(filepath.Join(td.Dir, "lifetime", "closure-verified.v*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return memos
}

// A quiescence check lets its caller replace the root context, so it accepts
// an ordinary task's closure only after proving the closure's files durable,
// and it writes nothing. A report of the same closure issues no proof; only a
// maintenance owner records the memo.
func TestTaskClosureIsProvenForEveryCallerThatActs(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
	closeTestLifetime(t, td)
	inspect := func(recording scanread.Mode) error {
		return inspectRuntimeTask(t.Context(), store, td.TaskID, false, supervisorref.SupervisorRef{}, nil, recording)
	}

	store.SetFaultInjector(&closureVerificationFailure{})
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if err := inspect(scanread.Observe); err != nil {
		t.Fatalf("closure report with a failing proof barrier = %v; want no barrier to fail", err)
	}
	for name, recording := range map[string]scanread.Mode{"proving": scanread.Prove, "recording": scanread.Record} {
		if err := inspect(recording); !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, errClosureVerificationFixture) {
			t.Fatalf("%s caller over an unproven closure = %v; want uncertain durability", name, err)
		}
	}
	if memos := closureMemos(t, td); len(memos) != 0 {
		t.Fatalf("a failed proof recorded a memo: %v", memos)
	}

	store.SetFaultInjector(nil)
	if err := inspect(scanread.Prove); err != nil {
		t.Fatalf("proving caller after the barrier recovered = %v", err)
	}
	if memos := closureMemos(t, td); len(memos) != 0 {
		t.Fatalf("a proving caller wrote a memo: %v", memos)
	}
	if err := inspect(scanread.Record); err != nil {
		t.Fatalf("recording owner after the barrier recovered = %v", err)
	}
	if memos := closureMemos(t, td); len(memos) != 1 {
		t.Fatalf("recording owner memos = %v, want one", memos)
	}
	if err := inspect(scanread.Mode(99)); !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("unknown recording = %v, want an invariant fault", err)
	}
}

func closeTestLifetime(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	lifecyclefixturelifetimefixture.RecordRecoverableLifetime(t, td, "memo-report-boot")
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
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
	data, err := controlrecord.MarshalCanonical(worker)
	if err != nil {
		t.Fatal(err)
	}
	code := 1
	if _, err = td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: taskdigest.ComputeSHA256(data), ChildPID: worker.PID,
		Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &code,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted); err != nil {
		t.Fatal(err)
	}
}
