package acceptance_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/acceptance"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/maintenancefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/publicationfixture"
	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	admissioneventfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"golang.org/x/sys/unix"
)

func TestAcceptedTerminalObservationLaunchesMaintenanceAfterCallerExpiry(t *testing.T) {
	store, operation, bound, job := admissionterminalfixture.NewRecordedTerminalCleanupFixture(t, admissionterminal.TerminalEvidence{})
	probe := maintenancefixture.New(t)
	client := probe.Client(t, bound)
	observation := queueobservation.InspectionObservation{
		Binding:  client.Binding(),
		Identity: operation.Request().SupervisorIdentity(),
		Job:      job,
		Matched:  true,
	}
	facts, terminal, acceptErr := acceptance.Completed(probe.Context(), operation, client, observation)
	if acceptErr != nil || !terminal || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("accepted terminal observation facts=%s terminal=%t err=%v", facts, terminal, acceptErr)
	}
	probe.Require(t, store.Root)
}

func TestInspectionWorkerExitFailureWithholdsMaintenanceUntilRetry(t *testing.T) {
	for _, tc := range []struct {
		succeeded bool
		fault     error
	}{{true, unix.EIO}, {false, unix.EIO}, {false, unix.ENOENT}, {true, unix.ENOENT}} {
		t.Run(fmt.Sprintf("succeeded=%t/%v", tc.succeeded, tc.fault), func(t *testing.T) {
			succeeded := tc.succeeded
			store, operation, bound, job := admissionterminalfixture.NewRecordedTerminalCleanupFixture(t, admissionterminal.TerminalEvidence{})
			job.Succeeded = succeeded
			admissioneventfixture.WriteTerminalEventStatus(t, store, job, admissioneventfixture.TerminalEventDoneState(succeeded))
			probe := maintenancefixture.New(t)
			client := probe.Client(t, bound)
			observation := queueobservation.InspectionObservation{
				Binding: client.Binding(), Identity: operation.Request().SupervisorIdentity(), Job: job, Matched: true,
			}
			fault := publicationfixture.Failure{Record: "worker-observation.json", LinkErr: tc.fault}.Inject()
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			facts, terminal, err := acceptance.Completed(probe.Context(), operation, client, observation)
			store.SetFaultInjector(nil)
			_, _, readErr := operation.ReadWorkerResultContext(t.Context())
			if !fault.Refused() || !errors.Is(err, tc.fault) || !task.RecordAbsent(readErr) {
				t.Fatalf("worker exit link failed=%t terminal=%t maintenance=%d err=%v result=%v", fault.Refused(), terminal, probe.Count(), err, readErr)
			}
			if facts != nil || terminal || probe.Count() != 0 {
				t.Fatalf("unpublished worker exit: facts=%s terminal=%t maintenance=%d err=%v", facts, terminal, probe.Count(), err)
			}
			facts, terminal, err = acceptance.Completed(probe.Context(), operation, client, observation)
			if succeeded {
				if !terminal || string(facts) != "{\"eligible\":true}\n" || err != nil {
					t.Fatalf("success retry = %s, %t, %v", facts, terminal, err)
				}
			} else if !terminal || facts != nil || !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) {
				t.Fatalf("failure retry = %s, %t, %v", facts, terminal, err)
			}
			probe.Require(t, store.Root)
		})
	}
}

// A completed pair requires its matching start. Its disappearance cannot
// justify a failed exit with no completion, or a wait for a successful one.
func TestInspectionCompletedPairRequiresStartBeforeExit(t *testing.T) {
	for _, succeeded := range []bool{false, true} {
		t.Run(fmt.Sprintf("success=%t", succeeded), func(t *testing.T) {
			store, operation, bound, job := admissionterminalfixture.NewRecordedTerminalCleanupFixture(t, admissionterminal.TerminalEvidence{})
			job.Succeeded = succeeded
			admissioneventfixture.WriteTerminalEventStatus(t, store, job, admissioneventfixture.TerminalEventDoneState(succeeded))
			probe := maintenancefixture.New(t)
			client := probe.Client(t, bound)
			observation := queueobservation.InspectionObservation{Binding: client.Binding(), Identity: operation.Request().SupervisorIdentity(), Job: job, Matched: true}
			restore := hideCompletedInspectionStart(t, store, operation)
			facts, terminal, err := acceptance.Completed(probe.Context(), operation, client, observation)
			_, _, exitErr := operation.ReadWorkerResultContext(t.Context())
			if !errors.Is(err, taskfault.ErrIdentityMismatch) || facts != nil || terminal || probe.Count() != 0 || !task.RecordAbsent(exitErr) {
				t.Fatalf("missing start: terminal=%t facts=%s err=%v maintenance=%d exit=%v", terminal, facts, err, probe.Count(), exitErr)
			}
			restore()
			facts, terminal, err = acceptance.Completed(probe.Context(), operation, client, observation)
			if !terminal || succeeded && (err != nil || string(facts) != "{\"eligible\":true}\n") || !succeeded && (facts != nil || !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable)) {
				t.Fatalf("retry: facts=%s terminal=%t err=%v", facts, terminal, err)
			}
			probe.Require(t, store.Root)
		})
	}
}

func hideCompletedInspectionStart(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation) func() {
	t.Helper()
	if _, _, err := operation.ReadCompletedContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	start := filepath.Join(store.Root, "inspections", operation.Request().IdentityID(), "start.json")
	if err := os.Rename(start, start+".saved"); err != nil {
		t.Fatal(err)
	}
	restore := sync.OnceFunc(func() {
		if err := os.Rename(start+".saved", start); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(restore)
	clear := prooffixture.FailProofs(t, store, 0)
	_, _, err := operation.ReadCompletedContext(t.Context())
	prooffixture.RequireUncertainOnly(t, err)
	clear()
	if _, _, err = operation.ReadCompletedContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("completed pair without start: %v", err)
	}
	return restore
}
