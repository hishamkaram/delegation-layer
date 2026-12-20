package operation

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/nativefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A recorded stop refuses eligible completion only once the read that found
// it is proven. With that proof failing, the completion returns the failed
// proof alone, never admission expiry beside it; the proven retry refuses.
func TestEligibleCompletionRefusesARecordedStopOnlyOnceProven(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	_, err = op.control.Put(recordname.StopRequest, contract.StopRequestRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.digest, NumericTaskID: 7, Supervisor: op.request.Binding.Supervisor, Deadline: op.request.Deadline})
	opfixture.Must(t, err)

	fault := &journaltest.OneShotProof{Dir: filepath.Join(store.Root, "inspections", op.request.IdentityID())}
	fault.Arm()
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	facts := json.RawMessage(`{"eligible":true}`)
	err = op.CompleteContext(t.Context(), contract.ResultEligible, facts, time.Unix(102, 0))
	if fault.Hits() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, contract.ErrAdmissionExpired) {
		t.Fatalf("eligible completion over an unproven stop = %v after %d failed proofs; want uncertain durability alone", err, fault.Hits())
	}
	store.SetFaultInjector(nil)
	if err = op.CompleteContext(t.Context(), contract.ResultEligible, facts, time.Unix(102, 0)); !errors.Is(err, contract.ErrAdmissionExpired) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("eligible completion over the proven stop = %v; want admission expiry", err)
	}
}

// An invalid claim record is reported as its operator fact only once the
// maintenance read that found it is proven. With that proof failing,
// preparation returns the failed proof alone; the proven retry reports the
// fact intact.
func TestMaintenancePreparationReportsAnInvalidClaimOnlyOnceProven(t *testing.T) {
	store, op, pin, queue := endedMaintenanceFixture(t)
	dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
	receipt := contract.ReceiptRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: "not-this-request", NumericTaskID: queue.NumericTaskID}
	data, err := controlrecord.MarshalCanonical(receipt)
	opfixture.Must(t, err)
	opfixture.Must(t, os.WriteFile(filepath.Join(dir, recordname.Receipt), data, 0o600))
	native := nativefixture.Observation{Boot: "inspection-boot"}

	fault := &journaltest.OneShotProof{Dir: dir}
	fault.Arm()
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	_, _, err = op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	var fact *controlfact.ControlFactError
	if fault.Hits() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.As(err, &fact) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("preparation over an unproven invalid claim = %v after %d failed proofs; want uncertain durability alone", err, fault.Hits())
	}
	store.SetFaultInjector(nil)
	_, _, err = op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	if !errors.As(err, &fact) || fact.ReasonCode != "invalid_evidence_record" || fact.Name != recordname.Receipt || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("preparation over the proven invalid claim = %v; want the invalid receipt fact", err)
	}
}

// A saved settlement whose evidence has since changed is reported changed by
// a maintenance observation only once the read is proven. With that proof
// failing, the observation returns the failed proof alone and never calls
// its observer; the proven retry reports the changed evidence.
func TestMaintenanceObservationReportsChangedSettlementOnlyOnceProven(t *testing.T) {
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
	observed := false
	observe := func(MaintenanceObservation) error {
		observed = true
		return nil
	}

	// The saved record is verified, and so proven, before its subject is
	// reread; the second proof is the one the changed-evidence verdict owes.
	fault := &journaltest.NthProof{Dir: dir, Fail: 2}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err = ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, nil, taskdir.ProveControlReads, observe)
	if fault.Seen() < 2 || observed || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("observation over an unproven changed settlement = %v (observed %t) after %d proofs; want uncertain durability alone", err, observed, fault.Seen())
	}
	store.SetFaultInjector(nil)
	err = ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, nil, taskdir.ProveControlReads, observe)
	if observed || !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("observation over the proven changed settlement = %v (observed %t); want the changed-evidence mismatch", err, observed)
	}
}
