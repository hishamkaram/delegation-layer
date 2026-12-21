package staged_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/queuereconcile"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitrecovery"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
)

// A stashed row's recovery records the supervisor receipt before enqueueing
// it. When that receipt's proof fails the observation reports the
// uncertainty with no admission and no enqueue, though the receipt is
// visible; once the proof succeeds the retried recovery enqueues and admits.
func TestStagedRecoveryReportsNoAdmissionBesideAnUnprovenReceipt(t *testing.T) {
	for _, path := range []string{"status", "submission"} {
		t.Run(path, func(t *testing.T) { testStagedRecoveryOverAnUnprovenReceipt(t, path) })
	}
}

func testStagedRecoveryOverAnUnprovenReceipt(t *testing.T, path string) {
	store, template, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, template) })
	td, req, client, options, commandLog := rowfixture.BoundTask(t, store, template, rowfixture.Stashed)
	permit, err := td.PrepareSubmission(client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	_, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	submit, err := td.ReadSubmission()
	if err != nil {
		t.Fatal(err)
	}
	observe := func() (task.Admission, error) {
		if path == "submission" {
			result := submitrecovery.ReconcileSubmittedContext(t.Context(), store.Root, td, req, meta, submit, superroute.SupervisorOptions{Options: options})
			return result.Admission, result.Err()
		}
		var response projected.Observation
		_, observeErr := queuereconcile.ReconcileStatusWithClient(t.Context(), store.Root, td, req, meta, spec, metaHash, client, &response)
		return response.Admission, observeErr
	}

	fault := prooffixture.Refuse("supervisor.ref.json")
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	admission, err := observe()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() != 1 || admission == task.AdmissionAdmitted || rowfixture.CommandCount(t, commandLog, "enqueue") != 0 {
		t.Fatalf("recovery over an unproven receipt = admission %v, %v after %d refused proofs; want uncertainty, no admission and no enqueue", admission, err, fault.Refused())
	}
	if _, readErr := td.ReadSupervisorReceipt(); readErr != nil {
		t.Fatalf("the unproven receipt is not visible, so the case does not exercise it: %v", readErr)
	}
	fault.Disarm()
	admission, err = observe()
	if err != nil || admission != task.AdmissionAdmitted || rowfixture.CommandCount(t, commandLog, "enqueue") != 1 {
		t.Fatalf("recovery over a proven receipt = admission %v, %v; want one enqueue and admission", admission, err)
	}
}

// A stashed row's recovery records its supervisor receipt on the submission it
// found, which a submitter may have published without its barrier. With that
// submission's proof failing the recovery reports the uncertainty with no
// receipt, no admission and no enqueue; once proven it records the receipt
// and admits.
func TestStagedRecoveryProvesTheSubmissionBeforeRecordingTheReceipt(t *testing.T) {
	store, template, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, template) })
	td, req, client, _, commandLog := rowfixture.BoundTask(t, store, template, rowfixture.Stashed)
	permit, err := td.PrepareSubmission(client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	_, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	observe := func() (task.Admission, error) {
		var response projected.Observation
		_, observeErr := queuereconcile.ReconcileStatusWithClient(t.Context(), store.Root, td, req, meta, spec, metaHash, client, &response)
		return response.Admission, observeErr
	}
	fault := prooffixture.Refuse("submit.json")
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	admission, err := observe()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() == 0 || admission == task.AdmissionAdmitted || rowfixture.CommandCount(t, commandLog, "enqueue") != 0 {
		t.Fatalf("recovery over an unproven submission = admission %v, %v after %d refused proofs; want uncertainty, no admission and no enqueue", admission, err, fault.Refused())
	}
	if _, statErr := os.Lstat(filepath.Join(td.Dir, "supervisor.ref.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("receipt recorded over an unproven submission: %v", statErr)
	}
	fault.Disarm()
	admission, err = observe()
	if err != nil || admission != task.AdmissionAdmitted || rowfixture.CommandCount(t, commandLog, "enqueue") != 1 {
		t.Fatalf("recovery over a proven submission = admission %v, %v; want one enqueue and admission", admission, err)
	}
	if _, err = td.ReadSupervisorReceipt(); err != nil {
		t.Fatalf("receipt missing after a proven recovery: %v", err)
	}
}
