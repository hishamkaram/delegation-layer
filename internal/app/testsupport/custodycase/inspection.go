package custodycase

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Inspection is one ended inspection row on a published private
// supervisor whose journal records a closed lifetime with a bound pool view.
type Inspection struct {
	Store        *taskdir.Store
	ID           int64
	Registration *lifetimerecord.LifetimeRegistrationRecord
}

func NewInspection(t *testing.T) Inspection {
	t.Helper()
	store := inspectionfixture.NewInspectionStore(t)
	supervisor, _, _ := terminalfixture.NewSupervisorWithEnvironment(t, store)
	operation, job := admissioncleanupfixture.NewTerminalInspectionCleanupOperation(t, store, supervisor, inspectioncontract.ResultEligible, true)
	registration := custodyfixture.RecordLifetimeUntil(t, operation, custodyfixture.NewPlacement(t), lifetimerecord.LifetimeTerminationCompleted, operation.Deadline())
	custodyfixture.BindView(t, registration)
	eventfixture.WriteTerminalEventStatus(t, store, job, eventfixture.TerminalEventDoneState(true))
	return Inspection{Store: store, ID: job.ID, Registration: registration}
}

func (f Inspection) RequireRowRetained(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(f.Store.Root, ".supervisor", "terminal-event-removals")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an inspection row with unreleased custody was removed: %v", err)
	}
	if !custodyfixture.Pending(t, f.Registration) {
		t.Fatal("a missing pool was treated as released")
	}
}

func (f Inspection) RequireReleasedAndRemoved(t *testing.T) {
	t.Helper()
	eventfixture.WaitForTestFileContent(t, filepath.Join(f.Store.Root, ".supervisor", "terminal-event-removals"), "7\n")
	if custodyfixture.Pending(t, f.Registration) {
		t.Fatal("the elected owner removed the row without releasing its recorded pool")
	}
}
