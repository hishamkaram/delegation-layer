package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

func testSubmissionFault(t *testing.T, fault string) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	target := "submit.json"
	if strings.HasPrefix(fault, "cleanup") {
		target = ""
	}
	hook := stagefixture.Track(target, fault)
	s.SetFaultInjector(hook)
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err == nil || permit != nil {
		t.Fatalf("failed %s granted permit: %v", fault, err)
	}
	if fault == "post-link" && !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("lost uncertainty %v", err)
	}
	if fault == "write" || fault == "short-write" || fault == "file-barrier" || fault == "close" || fault == "link" {
		testfiles.RequireAbsent(t, filepath.Join(td.Dir, "submit.json"))
	}
	assertFusedBarrierFault(t, td.Dir, hook.Events(), fault)
	s.SetFaultInjector(nil)
}

// assertFusedBarrierFault checks the faults at or after the link, where one
// directory barrier covers both the link and the stage removal.
func assertFusedBarrierFault(t *testing.T, dir string, events []string, fault string) {
	t.Helper()
	if fault == "cleanup" {
		// A failed stage unlink still attempts the barrier that makes the
		// linked destination durable, and the failure still denies the permit.
		if kinds := eventKinds(events); len(kinds) == 0 || kinds[len(kinds)-1] != "after-barrier" {
			t.Fatalf("unlink failure skipped the publication barrier: %v", events)
		}
	}
	if fault == "post-link" || fault == "after-barrier" {
		// The stage was unlinked before the barrier; no stage name remains.
		entries, readErr := os.ReadDir(dir)
		testassert.Must(t, readErr)
		for _, entry := range entries {
			if stagename.Recognized(entry.Name()) {
				t.Fatalf("%s left stage %s", fault, entry.Name())
			}
		}
	}
}

func TestCorruptSubmissionRefusalsNeedProof(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	receipt := submitfixture.Receipt(t, td)
	// Create the lifetime lock before faulting proofs of record reads.
	if proven, err := td.ProveUnlaunchedTaskContext(t.Context()); err != nil || proven {
		t.Fatalf("unexpected initial launch refusal: %t, %v", proven, err)
	}
	testfiles.Write(t, filepath.Join(td.Dir, "submit.json"), []byte(`{"a":1,"a":2}`))
	fault := prooffixture.FailRecords(td.Dir)
	td.store.SetFaultInjector(fault)
	t.Cleanup(func() { td.store.SetFaultInjector(nil) })
	if _, err := td.ReadSupervisorReceipt(); !errors.Is(err, controlrecord.ErrDuplicateKey) || fault.Proofs() != 0 {
		t.Fatalf("passive receipt read = %v, proofs = %d", err, fault.Proofs())
	}
	ctx := t.Context()
	if _, _, err := td.ReadUnlaunchedTaskReferenceContext(ctx); !errors.Is(err, controlrecord.ErrDuplicateKey) || fault.Proofs() != 0 {
		t.Fatalf("passive launch check = %v, proofs = %d", err, fault.Proofs())
	}
	actions := map[string]func() error{
		"inspect": func() error { _, err := td.InspectDurableContext(ctx); return err },
		"launch":  func() error { return td.RequireTaskLaunchPermissionContext(ctx) },
		"settle":  func() error { _, err := td.ProveUnlaunchedTaskContext(ctx); return err },
		"start": func() error {
			permit, err := td.PrepareStart(0)
			if permit != nil {
				t.Fatalf("start granted on corrupt submission: %v", permit.Release())
			}
			return err
		},
		"stop": func() error {
			permit, err := td.PrepareStopContext(ctx, td.TaskID, "user", time.Time{})
			if permit != nil {
				t.Fatalf("stop granted on corrupt submission: %v", permit.Release())
			}
			return err
		},
		"admit":   func() error { _, err := td.ReadDurableSupervisorReceipt(); return err },
		"record":  func() error { return td.RecordSupervisorReceipt(receipt) },
		"confirm": func() error { return td.RecordSupervisorReceiptContext(ctx, receipt) },
		"recover": func() error { return td.RecordRecoveredSupervisorReceiptContext(ctx, receipt) },
	}
	for name, act := range actions {
		if err := act(); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, controlrecord.ErrDuplicateKey) {
			t.Errorf("%s refused on unproven submission: %v", name, err)
		}
	}
	td.store.SetFaultInjector(nil)
	for name, act := range actions {
		if err := act(); !errors.Is(err, controlrecord.ErrDuplicateKey) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Errorf("%s after proof = %v", name, err)
		}
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.start"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", td.TaskID+".request.json"))
}

func TestReserveSubmissionProvesTheBindingItRefusesOn(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, s.RootID)
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	other := meta.SupervisorConfig
	other.ObservedVersion = "fixture-v2"
	s.SetFaultInjector(prooffixture.FailRecords(td.Dir))
	reservation, err := td.ReserveSubmissionContext(t.Context(), other)
	s.SetFaultInjector(nil)
	if reservation != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unproven supervisor mismatch returned %v, %v", reservation, err)
	}
	if reservation, err = td.ReserveSubmissionContext(t.Context(), other); reservation != nil || !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("proven supervisor mismatch returned %v, %v", reservation, err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "submit.json"))
}

// A repeated submission or start is refused as already done only on a guard
// record whose directory barrier was repeated: the first writer can have
// failed after its link, and a crash would then remove the refusal's witness.
func TestSubmissionAndStartRefusalsAcknowledgeTheirGuard(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	submitfixture.Submit[*SubmissionPermit](t, td)

	s.SetFaultInjector(prooffixture.FailWinner("submit.json"))
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	s.SetFaultInjector(nil)
	if permit != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrAlreadySubmitted) {
		t.Fatalf("repeated submission over an unacknowledged guard = %v, %v; want uncertain durability", permit, err)
	}
	if permit, err = td.PrepareSubmission(meta.SupervisorConfig); permit != nil || !errors.Is(err, task.ErrAlreadySubmitted) {
		t.Fatalf("repeated submission over a durable guard = %v, %v; want already submitted", permit, err)
	}

	start, err := td.PrepareStart(0)
	testassert.Must(t, err)
	testassert.Must(t, start.Release())
	s.SetFaultInjector(prooffixture.FailWinner("provider.start"))
	start, err = td.PrepareStart(0)
	s.SetFaultInjector(nil)
	if start != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("repeated start over an unacknowledged guard = %v, %v; want uncertain durability", start, err)
	}
	if start, err = td.PrepareStart(0); start != nil || !errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("repeated start over a durable guard = %v, %v; want already started", start, err)
	}
}
