package observation

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// workerObservationCleanupFault fails the legacy worker observation's staged
// cleanup once, after the observation is linked.
type workerObservationCleanupFault struct {
	faultfixture.BaseFaultInjector
	failed bool
}

func (f *workerObservationCleanupFault) OnCleanupDestination(destination, _ string) error {
	if f.failed || filepath.Base(destination) != "worker-observation.json" {
		return nil
	}
	f.failed = true
	return errors.New("injected worker observation stage cleanup failure")
}

// A legacy status poll whose failed worker exit record committed but left
// its staged file behind is replaced on reread by the durable decision that
// the worker is unavailable; the stage cleanup fault the replaced error
// carried still reaches the diagnostic reporter.
func TestLegacyStatusPollReportsAWorkerExitCleanupFaultItsRereadReplaces(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, time.Now().UTC(), "")
	admissionpollfixture.Complete(t, operation)
	if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	writeInspectionPollTestTerminalStatus(t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, false)
	client := admissionpollfixture.NewClient(t, bound, logPath, nil)
	identity := operation.Request().SupervisorIdentity()

	fault := &workerObservationCleanupFault{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	var reported []error
	facts, ended, err := pollInspectionStatus(t.Context(), operation, client, &identity, func(err error) { reported = append(reported, err) })
	store.SetFaultInjector(nil)
	if !fault.failed {
		t.Fatal("worker observation stage cleanup was never reached")
	}
	if !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) || !ended || facts != nil || errors.Is(err, task.ErrStageCleanup) {
		t.Fatalf("legacy poll over a committed failed worker exit = %s, %t, %v; want the durable unavailable decision alone", facts, ended, err)
	}
	if len(reported) != 1 || !errors.Is(reported[0], task.ErrStageCleanup) {
		t.Fatalf("reported stage cleanup faults = %v; want one ErrStageCleanup", reported)
	}
}

// An await error replaced by the durable recorded decision on its final
// reread still reports the stage cleanup fault it carried.
func TestAwaitFinalRereadReportsTheCleanupFaultItReplaces(t *testing.T) {
	_, operation := prooffixture.Completed(t)
	cleanup := fmt.Errorf("%w: %w", task.ErrStageCleanup, errors.New("injected stage cleanup failure"))
	var reported []error
	facts, err := finalizeInspectionAwait(t.Context(), operation, nil, cleanup, func(err error) { reported = append(reported, err) })
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("final reread = %s, %v; want the recorded eligible facts", facts, err)
	}
	if len(reported) != 1 || !errors.Is(reported[0], task.ErrStageCleanup) {
		t.Fatalf("reported stage cleanup faults = %v; want the replaced error's cleanup fault", reported)
	}
}
