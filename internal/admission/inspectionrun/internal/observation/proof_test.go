package observation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// A record read whose final proof failed is not an absence, even when the
// read itself met a missing record: the joined failure stays uncertain at
// every admission reader, and the retry over a proof that succeeds returns
// the reader's ordinary absence answer.
func TestInspectionCompletionReadersKeepAnUnprovenAbsenceUncertain(t *testing.T) {
	t.Run("completion hint", func(t *testing.T) {
		store, operation, _ := prooffixture.Incomplete(t)
		clear := prooffixture.FailProofs(t, store, 0)
		completed, err := inspectionCompletionHint(t.Context(), operation)
		prooffixture.RequireUncertainOnly(t, err)
		if completed {
			t.Fatalf("hint over an unproven absence = %t, %v; want uncertain durability", completed, err)
		}
		clear()
		if completed, err := inspectionCompletionHint(t.Context(), operation); completed || err != nil {
			t.Fatalf("hint retry = %t, %v; want proven absence", completed, err)
		}
	})
}

// An await whose proof fails returns that failure before its final local
// reread: the eligible facts recorded meanwhile are not returned beside it,
// and the retry repeats the proof and returns them.
func TestInspectionAwaitReturnsAFailedProofBeforeItsFinalReread(t *testing.T) {
	store, operation := prooffixture.Completed(t)
	store.SetFaultInjector(&prooffixture.DirectoryFault{Fail: 1})
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	facts, err := Await(t.Context(), operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	prooffixture.RequireUncertainOnly(t, err)
	if facts != nil {
		t.Fatalf("await over a failed proof = %s, %v; want only uncertain durability", facts, err)
	}
	store.SetFaultInjector(nil)
	facts, err = Await(t.Context(), operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("await retry = %s, %v; want the proven eligible facts", facts, err)
	}
}

// The post-deadline observation window recovers an expired await only: an
// expiry that carries a failed proof is returned as is, with no further proof
// or supervisor command.
func TestInspectionGraceKeepsAFailedProof(t *testing.T) {
	store, operation := prooffixture.Completed(t)
	client, err := pueue.NewClient(operation.Request().Binding.Supervisor, pueue.Options{Environment: os.Environ(), ObservationTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	awaitErr := errors.Join(inspectioncontract.ErrAdmissionExpired, prooferr.ErrUncertainDurability)
	counter := &prooffixture.DirectoryFault{Allow: 1 << 30}
	store.SetFaultInjector(counter)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	facts, err := AfterDeadline(t.Context(), operation, client, awaitErr)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || facts != nil || counter.Proofs != 0 {
		t.Fatalf("grace over a failed proof = %s, %v after %d proofs; want the failure and no proof", facts, err, counter.Proofs)
	}
}

// A status poll whose acceptance proof fails returns that failure before its
// local reread, and the retry proves and returns the eligible facts.
func TestInspectionStatusPollReturnsAFailedProofBeforeItsReread(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, time.Now().UTC(), taskmeta.RunnerOwnershipManaged)
	admissionpollfixture.Complete(t, operation)
	if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordWorkerSuccessContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	writeInspectionPollTestTerminalStatus(t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, true)
	client := admissionpollfixture.NewClient(t, bound, logPath, nil)
	identity := operation.Request().SupervisorIdentity()

	store.SetFaultInjector(&prooffixture.DirectoryFault{Fail: 1})
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	facts, ended, err := pollInspectionStatus(t.Context(), operation, client, &identity, admissionstagefixture.DiscardStageCleanup)
	prooffixture.RequireUncertainOnly(t, err)
	if facts != nil {
		t.Fatalf("status poll over a failed proof = %s, %t, %v; want only uncertain durability", facts, ended, err)
	}
	store.SetFaultInjector(nil)
	facts, _, err = pollInspectionStatus(t.Context(), operation, client, &identity, admissionstagefixture.DiscardStageCleanup)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("status poll retry = %s, %v; want the proven eligible facts", facts, err)
	}
}

// Journal contention is retried within the admission deadline, but never
// when the contended attempt also failed a proof: that failure is returned.
func TestInspectionJournalContentionRetryKeepsAFailedProof(t *testing.T) {
	_, operation := prooffixture.Completed(t)
	if !retryInspectionJournalContention(t.Context(), operation, task.ErrLockBusy) {
		t.Fatal("journal contention within the admission deadline was not retried")
	}
	if retryInspectionJournalContention(t.Context(), operation, errors.Join(task.ErrLockBusy, prooferr.ErrUncertainDurability)) {
		t.Fatal("journal contention beside a failed proof was retried")
	}
}
