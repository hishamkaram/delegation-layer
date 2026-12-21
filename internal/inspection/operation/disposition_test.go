package operation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/nativefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// armingNative arms the proof fault when the confirmation checks native
// absence, which falls between its subject read and its commit transaction.
type armingNative struct {
	nativefixture.Observation
	fault *journaltest.OneShotProof
}

func (n armingNative) ProcessAbsent(pid int, start string) (bool, error) {
	n.fault.Arm()
	return n.Observation.ProcessAbsent(pid, start)
}

// The commit transaction proves the subject it rereads before it writes.
// When that proof fails no write was attempted, so the confirmation stops
// with uncertain durability and publishes no settlement; the ambiguous-write
// replay is only for a write that could have reached storage.
func TestMaintenanceConfirmationWritesNothingAfterAFailedPrerequisiteProof(t *testing.T) {
	store, op, pin, queue := endedMaintenanceFixture(t)
	dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, nativefixture.Observation{Boot: "inspection-boot"})
	opfixture.Must(t, err)
	fault := &journaltest.OneShotProof{Dir: dir}
	store.SetFaultInjector(fault)
	winner, err := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, armingNative{Observation: nativefixture.Observation{Boot: "inspection-boot"}, fault: fault})
	store.SetFaultInjector(nil)
	if fault.Hits() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || winner != nil {
		t.Fatalf("confirmation over a failed prerequisite proof = %v, %v after %d failed proofs; want uncertain durability and no winner", winner, err, fault.Hits())
	}
	if _, statErr := os.Stat(filepath.Join(dir, recordname.Disposition)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a confirmation whose prerequisite proof failed published a settlement: %v", statErr)
	}
	if winner, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, nativefixture.Observation{Boot: "inspection-boot"}); err != nil || winner == nil || winner.Challenge != challenge {
		t.Fatalf("confirmation after the proof recovered = %v, %v", winner, err)
	}
}

// changingNative changes the inspection evidence and arms the proof fault
// when the confirmation checks native absence, between its subject read and
// its commit transaction.
type changingNative struct {
	nativefixture.Observation
	fault  *journaltest.OneShotProof
	change func()
}

func (n changingNative) ProcessAbsent(pid int, start string) (bool, error) {
	n.change()
	n.fault.Arm()
	return n.Observation.ProcessAbsent(pid, start)
}

// A commit transaction whose reread subject changed decides that the
// challenge is stale only after the reread is proven. When that proof fails
// the confirmation returns uncertain durability alone, never the stale
// verdict beside it, and publishes nothing; the retry proves the reread and
// only then refuses the stale challenge.
func TestMaintenanceConfirmationDecidesAChangedSubjectOnlyAfterItsProof(t *testing.T) {
	store, op, pin, queue := endedMaintenanceFixture(t)
	dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, nativefixture.Observation{Boot: "inspection-boot"})
	opfixture.Must(t, err)
	fault := &journaltest.OneShotProof{Dir: dir}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	changeEvidence := func() {
		result, resultErr := resultrecord.New(contract.ResultUnavailable, nil, op.digest, op.factsLimit())
		opfixture.Must(t, resultErr)
		_, resultErr = op.control.Put(recordname.Result, result)
		opfixture.Must(t, resultErr)
	}
	winner, err := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, changingNative{Observation: nativefixture.Observation{Boot: "inspection-boot"}, fault: fault, change: changeEvidence})
	if fault.Hits() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) || winner != nil {
		t.Fatalf("confirmation over an unproven changed subject = %v, %v after %d failed proofs; want uncertain durability alone and no winner", winner, err, fault.Hits())
	}
	if _, statErr := os.Stat(filepath.Join(dir, recordname.Disposition)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a confirmation over an unproven changed subject published a settlement: %v", statErr)
	}
	store.SetFaultInjector(nil)
	if winner, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, nativefixture.Observation{Boot: "inspection-boot"}); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) || winner != nil {
		t.Fatalf("confirmation retry over the proven changed subject = %v, %v; want the stale challenge refused", winner, err)
	}
}

// A saved disposition whose subject has since changed is reported stale only
// once the read of both is proven. When that proof fails the read returns
// uncertain durability alone, never the changed-evidence verdict beside it;
// the proven retry refuses the stale settlement.
func TestMaintenanceDispositionReadDecidesChangedEvidenceOnlyAfterItsProof(t *testing.T) {
	store, op, pin, queue := endedMaintenanceFixture(t)
	dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
	native := nativefixture.Observation{Boot: "inspection-boot"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	_, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	opfixture.Must(t, err)
	result, err := resultrecord.New(contract.ResultUnavailable, nil, op.digest, op.factsLimit())
	opfixture.Must(t, err)
	_, err = op.control.Put(recordname.Result, result)
	opfixture.Must(t, err)

	fault := &journaltest.OneShotProof{Dir: dir}
	fault.Arm()
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	record, err := op.ReadMaintenanceDispositionContext(t.Context(), pin)
	if fault.Hits() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) || record != nil {
		t.Fatalf("disposition read over unproven changed evidence = %v, %v after %d failed proofs; want uncertain durability alone", record, err, fault.Hits())
	}
	store.SetFaultInjector(nil)
	if record, err = op.ReadMaintenanceDispositionContext(t.Context(), pin); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) || record != nil {
		t.Fatalf("disposition read over proven changed evidence = %v, %v; want the stale settlement refused", record, err)
	}
}

// An observer's verdict over a maintenance read is decided over records the
// read proves only when it ends. When that proof fails the caller gets the
// failed proof alone and the verdict is withheld; the proven retry returns
// the verdict.
func TestMaintenanceObservationWithholdsItsVerdictUntilTheReadIsProven(t *testing.T) {
	store, op, _, queue := endedMaintenanceFixture(t)
	dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
	native := nativefixture.Observation{Boot: "inspection-boot"}
	verdict := &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: op.request.IdentityID(), FactKind: "maintenance_eligibility", Name: "terminal evidence", ReasonCode: "maintenance_already_eligible", NextAction: "run_supervisor_ensure_owner", Cause: task.ErrTerminalTask}
	fault := &journaltest.OneShotProof{Dir: dir}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	observe := func(MaintenanceObservation) error {
		fault.Arm()
		return verdict
	}
	err := ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), queue, native, taskdir.ProveControlReads, observe)
	var decided *controlfact.ControlFactError
	if fault.Hits() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.As(err, &decided) || errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("observation over an unproven read = %v after %d failed proofs; want uncertain durability alone", err, fault.Hits())
	}
	store.SetFaultInjector(nil)
	if err = ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), queue, native, taskdir.ProveControlReads, func(MaintenanceObservation) error { return verdict }); !errors.As(err, &decided) || decided != verdict || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("observation over the proven read = %v; want the observer's verdict", err)
	}
}

// cleanupThenFailedProof fails the staged file's cleanup and then every later
// directory proof, so a write that published keeps its cleanup fault while the
// transaction that wrote it cannot be proven.
type cleanupThenFailedProof struct {
	faultfixture.BaseFaultInjector
	cleaned bool
	proofs  int
}

func (f *cleanupThenFailedProof) OnCleanupUnlink(string) error {
	f.cleaned = true
	return errors.New("injected staged cleanup failure")
}

func (f *cleanupThenFailedProof) OnDirBarrier(string) error {
	if !f.cleaned {
		return nil
	}
	f.proofs++
	return errors.New("injected confirmation proof failure")
}

// A confirmation whose settlement published with a failed staged cleanup and
// whose transaction then fails its proof returns no winner, but keeps the
// cleanup fault beside the failed proof: the independent fault is reported,
// not lost behind the proof. The retry returns the proven winner.
func TestMaintenanceConfirmationKeepsItsCleanupFaultBesideAFailedProof(t *testing.T) {
	store, op, pin, queue := endedMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	fault := &cleanupThenFailedProof{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	winner, err := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	if !fault.cleaned || fault.proofs == 0 || winner != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, task.ErrStageCleanup) {
		t.Fatalf("confirmation with a failed cleanup and proof = %v, %v (cleaned %t, %d failed proofs); want no winner, uncertain durability and the cleanup fault", winner, err, fault.cleaned, fault.proofs)
	}
	store.SetFaultInjector(nil)
	if winner, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native); err != nil || winner == nil || winner.Challenge != challenge {
		t.Fatalf("confirmation retry = %v, %v; want the proven winner", winner, err)
	}
}
