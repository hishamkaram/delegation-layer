package cleanup

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/cleanup"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// inspectionDirectoryProof fails every directory barrier of one inspection
// journal while it is set.
type inspectionDirectoryProof struct {
	faultfixture.BaseFaultInjector
	dir string
}

func (f *inspectionDirectoryProof) OnDirBarrier(path string) error {
	if path == f.dir {
		return errors.New("injected inspection journal proof failure")
	}
	return nil
}

// candidateFaultIDs returns the job IDs of an error made only of candidate
// faults, through any joins, and whether it is one.
func candidateFaultIDs(err error) ([]int64, bool) {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var ids []int64
		for _, cause := range joined.Unwrap() {
			nested, partial := candidateFaultIDs(cause)
			if !partial {
				return nil, false
			}
			ids = append(ids, nested...)
		}
		return ids, len(ids) != 0
	}
	var fault *cleanup.CandidateError
	if !errors.As(err, &fault) || !errors.Is(fault, prooferr.ErrUncertainDurability) {
		return nil, false
	}
	return []int64{fault.JobID}, true
}

// Ordinary preparation reports a candidate whose evidence proof failed to the
// pass, which excludes it, instead of only logging it. An unrelated candidate
// is still prepared, and the retry prepares the failed one.
func TestPreparationReportsAnUnprovenCandidateToThePass(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	failed := f.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{})
	other := f.UnpreparedInspection(t, "b", 8, inspectioncontract.Binding{})
	cleanup := NewCleanup(&scriptedInspectionEvidence{}, absentWorkspace)
	jobs := []queuestatus.Job{failed, other}
	f.Store.SetFaultInjector(&inspectionDirectoryProof{dir: f.InspectionDir("a")})
	recoveryErr, err := cleanup.prepareCandidates(t.Context(), f.Store, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Supervisor), jobs, false)
	f.Store.SetFaultInjector(nil)
	if ids, partial := candidateFaultIDs(err); recoveryErr != nil || !partial || !slices.Equal(ids, []int64{7}) {
		t.Fatalf("preparation over one unproven candidate = %v, want only its candidate fault", err)
	}
	if workerObservationRecorded(t, f.Store, strings.Repeat("a", 32)) || !workerObservationRecorded(t, f.Store, strings.Repeat("b", 32)) {
		t.Fatal("preparation acted on the unproven candidate or skipped the unrelated one")
	}
	if err = cleanup.PrepareTerminalEvidence(t.Context(), f.Store.Root, f.Supervisor, jobs); err != nil || !workerObservationRecorded(t, f.Store, strings.Repeat("a", 32)) {
		t.Fatalf("preparation after the proof recovered = %v", err)
	}
}

// Authorization reports a candidate whose evidence proof failed beside the
// plan for the others, instead of silently withholding it, so the pass cannot
// end clean over it; the retry authorizes it.
func TestAuthorizationReportsAnUnprovenCandidateBesideThePlan(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	failed := endedInspection(f, t, "a", 7, inspectioncontract.Binding{})
	other := endedInspection(f, t, "b", 8, inspectioncontract.Binding{})
	cleanup := NewCleanup(nativeOnlyEvidence{evidence: &scriptedInspectionEvidence{}}, absentWorkspace)
	jobs := []queuestatus.Job{failed, other}
	f.Store.SetFaultInjector(&inspectionDirectoryProof{dir: f.InspectionDir("a")})
	plan, err := cleanup.authorizeCandidates(t.Context(), f.Store, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Supervisor), privateSuccessfulCleanupCandidates(f.Store.RootID, jobs))
	f.Store.SetFaultInjector(nil)
	if ids, partial := candidateFaultIDs(err); !partial || !slices.Equal(ids, []int64{7}) || !slices.Equal(plan.RemoveIDs, []int64{8}) {
		t.Fatalf("authorization over one unproven candidate = %+v, %v; want removal of 8 and the fault of 7", plan, err)
	}
	if got := authorize(f, t, cleanup, jobs); !slices.Equal(got, []int64{7, 8}) {
		t.Fatalf("authorization after the proof recovered removed %v, want [7 8]", got)
	}
}

// A settling inspection whose evidence proof failed is reported beside the
// plan instead of silently not settling, so the pass cannot end clean over
// it; an unrelated ended candidate is still authorized, and the retry settles.
func TestAuthorizationReportsAnUnprovenSettlingCandidate(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	settling := endedInspection(f, t, "a", 7, inspectioncontract.Binding{})
	settling.State = queueprotocol.StateRunning
	other := endedInspection(f, t, "b", 8, inspectioncontract.Binding{})
	cleanup := NewCleanup(nativeOnlyEvidence{evidence: &scriptedInspectionEvidence{}}, absentWorkspace)
	candidates := privateSuccessfulCleanupCandidates(f.Store.RootID, []queuestatus.Job{settling, other})
	group := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Supervisor)
	f.Store.SetFaultInjector(&inspectionDirectoryProof{dir: f.InspectionDir("a")})
	plan, err := cleanup.authorizeCandidates(t.Context(), f.Store, group, candidates)
	f.Store.SetFaultInjector(nil)
	if ids, partial := candidateFaultIDs(err); !partial || !slices.Equal(ids, []int64{7}) || plan.Settling || !slices.Equal(plan.RemoveIDs, []int64{8}) {
		t.Fatalf("authorization over an unproven settling candidate = %+v, %v; want removal of 8, no settling and the fault of 7", plan, err)
	}
	if plan, err = cleanup.authorizeCandidates(t.Context(), f.Store, group, candidates); err != nil || !plan.Settling {
		t.Fatalf("authorization after the proof recovered = %+v, %v; want settling", plan, err)
	}
}

// validationProofEvidence is custody evidence whose lifetime validation of one
// inspection issues an acting receipt read, so a validation proof is a real
// journal barrier that the armed fault can fail.
type validationProofEvidence struct {
	*scriptedInspectionEvidence
	fault *oneShotInspectionProof
	id    string
	arm   *bool
}

func (e validationProofEvidence) ValidateLifetime(ctx context.Context, operation *inspectionop.Operation, id string, job queuestatus.Job) error {
	if operation.Request().TaskID == e.id {
		e.fault.armed = *e.arm
		_, err := operation.ReceiptContext(ctx)
		return err
	}
	return e.scriptedInspectionEvidence.ValidateLifetime(ctx, operation, id, job)
}

// Custody release reports a candidate whose validation proof failed as a
// candidate error, so the pass excludes it before authorization, instead of
// treating it as invalid evidence. An unrelated candidate is still released,
// and the retry releases the failed one.
func TestCustodyReleaseReportsAnUnprovenCandidate(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	failed := f.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{})
	other := f.UnpreparedInspection(t, "b", 8, inspectioncontract.Binding{})
	fault := &oneShotInspectionProof{}
	arm := true
	evidence := validationProofEvidence{scriptedInspectionEvidence: &scriptedInspectionEvidence{}, fault: fault, id: strings.Repeat("a", 32), arm: &arm}
	cleanup := NewCleanup(evidence, absentWorkspace)
	group := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Supervisor)
	jobs := []queuestatus.Job{failed, other}
	f.Store.SetFaultInjector(fault)
	defer f.Store.SetFaultInjector(nil)
	err := cleanup.releaseCandidatesCustody(t.Context(), f.Store, group, jobs)
	if ids, partial := candidateFaultIDs(err); !partial || !slices.Equal(ids, []int64{7}) || fault.hits != 1 {
		t.Fatalf("custody over one unproven candidate = %v (proof hits %d), want only its candidate error", err, fault.hits)
	}
	if got := evidence.recorded(); !slices.Equal(got, []string{"prepare:" + strings.Repeat("b", 32)}) {
		t.Fatalf("custody acted on %v, want only the unrelated candidate", got)
	}
	arm = false
	if err = cleanup.releaseCandidatesCustody(t.Context(), f.Store, group, jobs); err != nil || !slices.Contains(evidence.recorded(), "prepare:"+strings.Repeat("a", 32)) {
		t.Fatalf("custody after the proof recovered = %v, calls %v", err, evidence.recorded())
	}
}
