package quiescence

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/internal/inventory"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	fixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

func TestCooperativeInspectionSettlementIsBlockedWithoutHidingFaults(t *testing.T) {
	id := strings.Repeat("c", 32)
	lifetime := cooperativeInspectionBlockerLifetime(t, id)
	observation := inspectionop.MaintenanceObservation{Lifetime: lifetimeread.ControlLifetimeObservation{Records: lifetime, OwnerPresent: true}, SettlementEligible: true}
	required, err := inspectInspectionObservation(t.Context(), id, false, false, observation)
	if err != nil || !required {
		t.Fatalf("settlement guidance did not require canonical queue validation: required=%t err=%v", required, err)
	}
	_, err = inspectInspectionObservation(t.Context(), id, false, true, observation)
	var pending *maintenancepolicy.MaintenanceError
	if !errors.As(err, &pending) || !maintenancepolicy.MaintenanceBusy(err) || pending.Assessment.Readiness != "blocked" || pending.Assessment.FirstBlocker == nil || pending.Assessment.FirstBlocker.ReasonCode != "inspection_closure_unproven" || pending.Assessment.FirstBlocker.NextAction != "settle_inspection" {
		t.Fatalf("cooperative inspection did not report supported settlement blocker: %v", err)
	}
	if maintenancepolicy.MaintenanceBusy(errors.Join(err, os.ErrPermission)) {
		t.Fatal("settlement blocker hid an independent evidence fault")
	}
	observation.Lifetime.OwnerPresent = false
	observation.SettlementEligible = false
	_, err = inspectInspectionObservation(t.Context(), id, false, true, observation)
	var fact *controlfact.ControlFactError
	if maintenancepolicy.MaintenanceBusy(err) || !errors.As(err, &fact) || !errors.Is(err, task.ErrEvidenceFault) || fact.ReasonCode != "inspection_exit_unobservable" {
		t.Fatalf("missing inspection owner was downgraded to settlement blocker: %v", err)
	}
}

func cooperativeInspectionBlockerLifetime(t *testing.T, id string) *taskdir.ControlLifetime {
	t.Helper()
	store := fixtureinspection.NewInspectionStore(t)
	control, err := store.OpenInspectionContext(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	deadline := time.Now().UTC().Add(time.Hour)
	lifetime, err := taskdir.NewControlLifetime(control, store.RootID, id, lifetimerecord.LifetimeOwnerInspection, taskdigest.ComputeSHA256([]byte("inspection settlement blocker")), deadline)
	if err != nil {
		t.Fatal(err)
	}
	_, err = lifetime.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "inspection-blocker-plan", BootID: "inspection-blocker-boot", Deadline: deadline})
	if err != nil {
		t.Fatal(err)
	}
	_, err = lifetime.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "inspection-blocker-scope", BootID: "inspection-blocker-boot", Deadline: deadline})
	if err != nil {
		t.Fatal(err)
	}
	_, err = lifetime.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 2101, ProcessStart: "inspection-blocker-worker", BootID: "inspection-blocker-boot"})
	if err != nil {
		t.Fatal(err)
	}
	return lifetime
}

func TestRuntimeInspectionBusyCannotHideLaterMissingEvidence(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	f.UnpreparedInspection(t, "a", 4, inspectioncontract.Binding{})
	f.UnpreparedInspection(t, "b", 5, inspectioncontract.Binding{})
	first, err := inspectionop.LoadOperationContext(t.Context(), f.Store, strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := first.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	owner, err := first.TryAcquireLifetimeOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := owner.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	path := filepath.Join(f.Store.Root, "inspections", strings.Repeat("b", 32))
	if err = os.Remove(filepath.Join(path, "request.json")); err != nil {
		t.Fatal(err)
	}
	candidates := inventory.List{Inspections: []string{strings.Repeat("a", 32), strings.Repeat("b", 32)}}
	err = inspectRuntimeCandidates(t.Context(), f.Store, candidates, false, f.Supervisor, nil, scanread.Observe)
	if !errors.Is(err, task.ErrLockBusy) || !errors.Is(err, os.ErrNotExist) || maintenancepolicy.MaintenanceBusy(err) {
		t.Fatalf("later fault lost behind owner contention: %v", err)
	}
}
