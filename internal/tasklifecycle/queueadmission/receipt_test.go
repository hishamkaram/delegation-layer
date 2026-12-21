package queueadmission_test

import (
	"errors"
	"path/filepath"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/queuereconcile"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/runnerstart"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/staged"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitrecovery"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
)

// A valid receipt is acknowledged by name. A refusal on invalid bytes is
// proven at the task directory. Count both, including successful retries.
type receiptProof struct {
	faultfixture.BaseFaultInjector
	dir   string
	fail  error
	count int
}

func (p *receiptProof) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) != "supervisor.ref.json" {
		return nil
	}
	return p.OnDirBarrier(filepath.Dir(path))
}

func (p *receiptProof) OnDirBarrier(dir string) error {
	if dir != p.dir {
		return nil
	}
	p.count++
	return p.fail
}

type receiptResult struct {
	view projected.Observation
	row  queueobservation.Observation
	err  error
}

// The supervisor has already completed row 7. A stale stashed observation
// therefore takes the same race-recovery path as a concurrent enqueue.
func TestAdmissionProvesReceiptBeforeAcceptingOrRefusing(t *testing.T) {
	for _, state := range []string{"different-row", "different-submission", "malformed", "matching", "missing"} {
		t.Run(state, func(t *testing.T) { exerciseReceiptReaders(t, state) })
	}
}

func exerciseReceiptReaders(t *testing.T, state string) {
	store, template, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, template) })
	td, req, client, options, log := rowfixture.BoundTask(t, store, template, rowfixture.Ended)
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
	stale := queueobservation.Observation{
		Matched: true, State: queueprotocol.StateStashed, Group: "default",
		Identity: queueidentity.TaskIdentity(req, meta, spec, metaHash, nil),
		Binding:  client.Binding(), NumericTaskID: 7,
	}
	seedReceipt(t, store, td, state, stale)
	supervisor := superroute.SupervisorOptions{Options: options}
	readers := map[string]func() receiptResult{
		"status": func() (r receiptResult) {
			r.row, r.err = queuereconcile.ReconcileStatusWithClient(t.Context(), store.Root, td, req, meta, spec, metaHash, client, &r.view)
			return r
		},
		"runner": func() (r receiptResult) {
			owner, row, reconcileErr := runnerstart.ReconcileRunner(t.Context(), store.Root, &r.view, td, req, meta, supervisor)
			r.row, r.err = row, errors.Join(reconcileErr, owner.Close())
			return r
		},
		"submission": func() receiptResult {
			result := submitrecovery.ReconcileSubmittedContext(t.Context(), store.Root, td, req, meta, submit, supervisor)
			return receiptResult{view: result.Observation, err: result.Err()}
		},
		"staged": func() (r receiptResult) {
			r.row, r.err = staged.RecoverStagedSubmission(t.Context(), store.Root, td, client, stale)
			return r
		},
	}
	for path, read := range readers {
		t.Run(path, func(t *testing.T) {
			proof := &receiptProof{dir: td.Dir, fail: errors.New("receipt barrier refused")}
			store.SetFaultInjector(proof)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			checkReceipt(t, state, path, proof, read)
		})
	}
	if rowfixture.CommandCount(t, log, "add") != 0 || rowfixture.CommandCount(t, log, "enqueue") != 0 {
		t.Fatal("reconciliation added or enqueued work for an ended row")
	}
	if state == "missing" {
		if _, readErr := td.ReadSupervisorReceipt(); !task.RecordAbsent(readErr) {
			t.Fatalf("absent receipt changed during reconciliation: %v", readErr)
		}
	}
}

func seedReceipt(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir, state string, stale queueobservation.Observation) {
	t.Helper()
	receipt, err := stale.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(td.Dir, "supervisor.ref.json")
	switch state {
	case "missing":
		return
	case "malformed":
		rowfixture.WriteJSON(t, path, true)
		return
	case "different-submission":
		receipt.SpecSHA256 = taskdigest.ComputeSHA256([]byte("other specification"))
		rowfixture.WriteJSON(t, path, receipt)
		return
	case "different-row":
		receipt.NumericTaskID = 8
	}
	fault := prooffixture.Refuse("supervisor.ref.json")
	store.SetFaultInjector(fault)
	defer store.SetFaultInjector(nil)
	if err = td.RecordSupervisorReceipt(*receipt); !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() != 1 {
		t.Fatalf("receipt publication = %v after %d refused barriers", err, fault.Refused())
	}
	if visible, readErr := td.ReadSupervisorReceipt(); readErr != nil || *visible != *receipt {
		t.Fatalf("failed publication did not leave the intended receipt: %v", readErr)
	}
}

func checkReceipt(t *testing.T, state, path string, proof *receiptProof, read func() receiptResult) {
	t.Helper()
	if path == "status" || state == "missing" {
		got := read()
		if proof.count != 0 {
			t.Errorf("passive status or absent receipt cost %d barriers", proof.count)
		}
		requireReceiptVerdict(t, state, path, got)
		return
	}
	requireReceiptWithheld(t, proof, read())
	proof.count, proof.fail = 0, nil
	got := read()
	if proof.count != 1 {
		t.Errorf("clean retry cost %d barriers, want one", proof.count)
	}
	requireReceiptVerdict(t, state, path, got)
}

func requireReceiptWithheld(t *testing.T, proof *receiptProof, got receiptResult) {
	t.Helper()
	if proof.count != 1 || !errors.Is(got.err, prooferr.ErrUncertainDurability) || !errors.Is(got.err, proof.fail) {
		t.Errorf("failed proof cost %d barriers, got %v, want durability uncertainty and its cause", proof.count, got.err)
	}
	var fact *controlfact.ControlFactError
	if errors.Is(got.err, taskfault.ErrIdentityMismatch) || errors.Is(got.err, task.ErrEvidenceFault) || errors.As(got.err, &fact) {
		t.Errorf("unproven receipt verdict escaped: %v", got.err)
	}
	if got.view.Admission == task.AdmissionAdmitted || got.view.Supervisor != nil || got.view.LivenessObserved {
		t.Error("unproven receipt projected admission, supervisor or liveness")
	}
	if got.row.Matched || got.row.NumericTaskID != 0 || got.row.Identity.NumericTaskID != nil {
		t.Error("unproven receipt returned a row or numeric identity")
	}
}

func requireMatchedReceipt(t *testing.T, path string, got receiptResult) {
	t.Helper()
	if got.err != nil {
		t.Fatal(got.err)
	}
	if path == "staged" {
		if !got.row.Matched || got.row.NumericTaskID != 7 || got.row.State != queueprotocol.StateEnded {
			t.Fatalf("recovered row = %+v", got.row)
		}
		return
	}
	supervisor := got.view.Supervisor
	if got.view.Admission != task.AdmissionAdmitted || supervisor == nil || !supervisor.Matched ||
		supervisor.NumericTaskID == nil || *supervisor.NumericTaskID != 7 {
		t.Fatal("matching receipt did not establish admission to row 7")
	}
}

func requireReceiptVerdict(t *testing.T, state, path string, got receiptResult) {
	t.Helper()
	if state == "matching" {
		requireMatchedReceipt(t, path, got)
		return
	}
	if got.err == nil || errors.Is(got.err, prooferr.ErrUncertainDurability) || got.view.Admission == task.AdmissionAdmitted {
		t.Fatalf("receipt refusal = admission %v, error %v", got.view.Admission, got.err)
	}
	switch state {
	case "missing":
		var want error = task.ErrEvidenceFault
		if path == "staged" {
			want = queueprotocol.ErrUnknown
		}
		if !errors.Is(got.err, want) {
			t.Fatalf("missing receipt = %v, want %v", got.err, want)
		}
	case "different-row":
		if !errors.Is(got.err, queueprotocol.ErrUnknown) {
			t.Fatalf("wrong row: %v", got.err)
		}
	case "different-submission":
		if !errors.Is(got.err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("wrong submission: %v", got.err)
		}
	case "malformed":
		var fact *controlfact.ControlFactError
		if !errors.As(got.err, &fact) || fact.Name != "supervisor.ref.json" {
			t.Fatalf("malformed receipt: %v", got.err)
		}
	}
}
