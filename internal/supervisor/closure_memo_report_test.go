package supervisor

import (
	"bytes"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

type closureMemoLinkFailure struct{ taskdir.BaseFaultInjector }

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
	lifecyclefixture.PrepareAppBudgetRecords(t, td)
	closeTestLifetime(t, td)
	store.SetFaultInjector(&closureMemoLinkFailure{})
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })
	if err := inspectRuntimeTask(t.Context(), store, td.TaskID, false, task.SupervisorRef{}, nil, recordClosure); err != nil {
		t.Fatalf("memo failure replaced proven closure: %v", err)
	}
	if report := logged.String(); !strings.Contains(report, td.TaskID) || !strings.Contains(report, "closure memo not confirmed") || !strings.Contains(report, "fixture memo link failure") {
		t.Fatalf("memo failure was not reported: %q", report)
	}
}

func closeTestLifetime(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	lifecyclefixture.RecordRecoverableLifetime(t, td, "memo-report-boot")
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
	code := 1
	if _, err = td.RecordLifetimeWorkerWaitContext(t.Context(), taskdir.LifetimeWorkerWaitFacts{
		WorkerSHA256: task.ComputeSHA256(data), ChildPID: worker.PID,
		Result: task.LifetimeWorkerWaitExitError, ExitCode: &code,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeTerminationContext(t.Context(), task.LifetimeTerminationCompleted); err != nil {
		t.Fatal(err)
	}
}
