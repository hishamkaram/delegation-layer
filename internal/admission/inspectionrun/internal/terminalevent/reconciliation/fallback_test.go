package reconciliation_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/observation"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/terminalevent/testsupport/maintenancebatch"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/terminalevent/testsupport/maintenanceproof"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissioneventfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestAwaitInspectionRejectsFailedPrivateTerminalEventAfterCurrentQueueReconciliation(t *testing.T) {
	// Observe the real persisted wake before running its controlled owner; host
	// scheduling is not a five-second cleanup contract.
	supervisor := newTerminalEventClockSupervisor(t)
	runTerminalEventClockBubble(t, supervisor, func(t *testing.T, scope *terminalEventClockScope) {
		probe, baseline := misleadingTerminalEventInspection(t, supervisor)
		ctx, cancel := context.WithTimeout(scope.ctx, inspectioncontract.AdmissionTimeout)
		defer cancel()
		facts, err := observation.Await(ctx, probe.operation, supervisor.client, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
		if facts != nil || !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) {
			t.Fatalf("failed terminal event admission facts=%s err=%v", facts, err)
		}
		requireFailedInspectionObservation(t, ctx, probe.operation)
		journal := maintenanceproof.Read(t, supervisor.store.Root)
		if journal.Requested != baseline.journal.Requested+1 || journal.Attempted != baseline.journal.Attempted || journal.FullRequested != baseline.journal.FullRequested {
			t.Fatalf("admission did not hand off one unattempted candidate wake: journal=%+v baseline=%+v", journal, baseline.journal)
		}
		maintenancebatch.Run(t, ctx, supervisor.client, supervisor.launches.Load(), 1)
		removals, readErr := os.ReadFile(filepath.Join(supervisor.store.Root, ".supervisor", "terminal-event-removals"))
		if readErr != nil || string(removals) != "7\n" {
			t.Fatalf("failed-row cleanup removals=%q err=%v, want 7", removals, readErr)
		}
		requireTerminalEventClockCleanup(t, ctx, supervisor, baseline, 1, 2, probe.job.ID)
		requireFailedInspectionObservation(t, ctx, probe.operation)
	})
}

// misleadingTerminalEventInspection records a successful callback for a failed
// queue row, with the original operation format and no extra lifetime evidence.
func misleadingTerminalEventInspection(t *testing.T, supervisor terminalEventClockSupervisor) (terminalEventClockInspection, terminalEventClockBaseline) {
	t.Helper()
	operation, job := admissioncleanupfixture.NewTerminalInspectionCleanupOperation(t, supervisor.store, supervisor.client, inspectioncontract.ResultEligible, true)
	// Setup belongs to the test lifetime, before the bounded admission phase.
	ctx := t.Context()
	if err := operation.RecordReceiptContext(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	job.Succeeded = false
	admissioneventfixture.WriteTerminalEventStatus(t, supervisor.store, job, admissioneventfixture.TerminalEventDoneState(job.Succeeded))
	if err := supervisor.client.RegisterPrivateTerminalEvent(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if enabled, enabledErr := supervisor.client.PrivateTerminalEventsEnabled(ctx); enabledErr != nil || !enabled {
		t.Fatalf("terminal events enabled=%t err=%v", enabled, enabledErr)
	}
	baseline := requireTerminalEventClockBaseline(t, supervisor, job.ID)
	if err := pueue.RecordPrivateTerminalEvent(ctx, supervisor.store.Root, job.ID, "0"); err != nil {
		t.Fatal(err)
	}
	if event, found, readErr := supervisor.client.ReadPrivateTerminalEvent(ctx, job.ID); readErr != nil || !found || !event.Succeeded {
		t.Fatalf("successful callback hint for failed row = %+v found=%t err=%v", event, found, readErr)
	}
	return terminalEventClockInspection{operation: operation, job: job}, baseline
}

func requireFailedInspectionObservation(t *testing.T, ctx context.Context, operation *inspectionop.Operation) {
	t.Helper()
	if _, succeeded, readErr := operation.ReadWorkerResultContext(ctx); readErr != nil || succeeded {
		t.Fatalf("failed observation was not retained: succeeded=%t err=%v", succeeded, readErr)
	}
}

func assertTerminalMaintenanceStatusCalls(t *testing.T, statusCalls, unfilteredStatusCalls, wantTotal int32) {
	t.Helper()
	if statusCalls != wantTotal || unfilteredStatusCalls != wantTotal-1 {
		t.Fatalf("completed inspection made status_calls=%d unfiltered_status_calls=%d, want %d total with one streamed cleanup authorization/revalidation pair", statusCalls, unfilteredStatusCalls, wantTotal)
	}
}

func TestAwaitInspectionFallsBackToExactRowWhenTerminalEventRegistrationOrCallbackFails(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		TerminalEventRegistered        bool
		TerminalEventRegistrationKnown bool
	}{{
		name:                           "registration failure",
		TerminalEventRegistrationKnown: true,
	}, {
		name:                           "callback failure",
		TerminalEventRegistrationKnown: true,
		TerminalEventRegistered:        true,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			testInspectionTerminalEventFallback(t, tc.TerminalEventRegistrationKnown, tc.TerminalEventRegistered)
		})
	}
}

func testInspectionTerminalEventFallback(t *testing.T, registrationKnown, registered bool) {
	t.Helper()
	supervisor := newTerminalEventClockSupervisor(t)
	runTerminalEventClockBubble(t, supervisor, func(t *testing.T, scope *terminalEventClockScope) {
		probe := newTerminalEventClockInspection(t, supervisor, 0, registered)
		admissioneventfixture.WriteTerminalEventStatus(t, supervisor.store, probe.job, admissioneventfixture.TerminalEventDoneState(probe.job.Succeeded))
		baseline := requireTerminalEventClockBaseline(t, supervisor, probe.job.ID)
		ctx, cancel := context.WithTimeout(scope.ctx, hanglimit.Duration)
		defer cancel()
		facts, err := observation.Await(ctx, probe.operation, supervisor.client, inspectionqueue.Submission{
			TerminalEventRegistrationKnown: registrationKnown,
			TerminalEventRegistered:        registered,
		}, admissionstagefixture.DiscardStageCleanup)
		if err != nil || string(facts) != "{\"eligible\":true}\n" {
			t.Fatalf("exact terminal-row fallback facts=%s err=%v", facts, err)
		}
		requireTerminalEventClockUnexpired(t, probe.operation)
		requireTerminalEventClockCandidates(t, ctx, supervisor, baseline, probe.job.ID)
		maintenancebatch.Run(t, ctx, supervisor.client, supervisor.launches.Load(), 1)
		removed, readErr := os.ReadFile(filepath.Join(supervisor.store.Root, ".supervisor", "terminal-event-removals"))
		if readErr != nil {
			t.Fatalf("private queue maintenance completed without removal record: %v", readErr)
		}
		if string(removed) != "7\n" {
			t.Fatalf("fallback removal contents=%q, want %q", removed, "7\n")
		}
		// One exact reconciliation and one candidate revalidation, then one
		// cleanup authorization/revalidation pair.
		requireTerminalEventClockCleanup(t, ctx, supervisor, baseline, 2, 2, probe.job.ID)
	})
}
