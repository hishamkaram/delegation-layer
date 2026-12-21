package cleanup

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// oneShotInspectionProof fails the first inspection journal proof issued
// while it is armed.
type oneShotInspectionProof struct {
	faultfixture.BaseFaultInjector
	armed bool
	hits  int
}

func (f *oneShotInspectionProof) OnDirBarrier(path string) error {
	if !f.armed || !strings.Contains(path, string(filepath.Separator)+"inspections"+string(filepath.Separator)) {
		return nil
	}
	f.armed = false
	f.hits++
	return errors.New("injected inspection journal proof failure")
}

// recordingRecovery is an inspection evidence port that counts recovery and
// validation, and validates through an acting receipt read so a validation
// proof is a real journal barrier.
type recordingRecovery struct {
	fault     *oneShotInspectionProof
	armOnRead bool
	validated int
	recovered int
}

func (r *recordingRecovery) ValidateLifetime(ctx context.Context, operation *inspectionop.Operation, _ string, _ queuestatus.Job) error {
	r.validated++
	if r.armOnRead {
		r.fault.armed = true
	}
	_, err := operation.ReceiptContext(ctx)
	return err
}

func (r *recordingRecovery) RecoverLifetime(context.Context, *inspectionop.Operation) error {
	r.recovered++
	return nil
}

func (*recordingRecovery) RecordedTerminal(context.Context, *inspectionop.Operation) (bool, error) {
	return true, nil
}

func assertNoWorkerObservation(t *testing.T, store *taskdir.Store) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(store.Root, "inspections", "*", "worker-observation.json"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("a failed proof was followed by a worker observation: %v %v", matches, err)
	}
}

// Ended-job preparation recovers lifetime evidence only when validation read
// and proved it invalid. A failed validation proof is retried, never
// recovered, and records no worker exit.
func TestEndedInspectionPreparationDoesNotRecoverAFailedValidationProof(t *testing.T) {
	fixture := supervisorrowfixture.NewCustodyCleanupFixture(t)
	job := fixture.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{})
	fault := &oneShotInspectionProof{}
	evidence := &recordingRecovery{fault: fault, armOnRead: true}
	fixture.Store.SetFaultInjector(fault)
	err := NewCleanup(evidence, absentWorkspace).PrepareEndedInspectionEvidence(t.Context(), fixture.Store, fixture.Legacy, strings.Repeat("a", 32), job)
	fixture.Store.SetFaultInjector(nil)
	if fault.hits != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || evidence.recovered != 0 {
		t.Fatalf("preparation over a failed validation proof = %v after %d failed proofs and %d recoveries; want uncertain durability and no recovery", err, fault.hits, evidence.recovered)
	}
	assertNoWorkerObservation(t, fixture.Store)
	evidence.armOnRead = false
	if err = NewCleanup(evidence, absentWorkspace).PrepareEndedInspectionEvidence(t.Context(), fixture.Store, fixture.Legacy, strings.Repeat("a", 32), job); err != nil || evidence.recovered != 0 {
		t.Fatalf("preparation after the proof recovered = %v with %d recoveries", err, evidence.recovered)
	}
}

// A fenced maintenance candidate whose ended-job inspection fails its proof
// stops there: it neither prepares evidence nor recovers lifetime state.
func TestFencedMaintenanceCandidateStopsOnAFailedInspectionProof(t *testing.T) {
	fixture := supervisorrowfixture.NewCustodyCleanupFixture(t)
	job := fixture.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{})
	fault := &oneShotInspectionProof{armed: true}
	evidence := &recordingRecovery{fault: fault}
	fixture.Store.SetFaultInjector(fault)
	err := NewCleanup(evidence, absentWorkspace).prepareMaintenanceCandidate(t.Context(), fixture.Store, fixture.Legacy, privateCleanupCandidate{job: job, taskID: strings.Repeat("a", 32)}, true)
	fixture.Store.SetFaultInjector(nil)
	if fault.hits != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || evidence.validated != 0 || evidence.recovered != 0 {
		t.Fatalf("fenced candidate over a failed proof = %v after %d failed proofs, %d validations, %d recoveries; want uncertain durability and no preparation", err, fault.hits, evidence.validated, evidence.recovered)
	}
	assertNoWorkerObservation(t, fixture.Store)
}

// A rowless inspection whose acting observation fails its proof is not
// recovered: the failure says nothing about the inspection's lifetime.
func TestRowlessInspectionIsNotRecoveredOverAFailedProof(t *testing.T) {
	fixture := supervisorrowfixture.NewCustodyCleanupFixture(t)
	fixture.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{})
	fault := &oneShotInspectionProof{armed: true}
	evidence := &recordingRecovery{fault: fault}
	fixture.Store.SetFaultInjector(fault)
	err := NewCleanup(evidence, absentWorkspace).recoverRowlessInspection(t.Context(), fixture.Store, strings.Repeat("a", 32), fixture.Supervisor, nil)
	fixture.Store.SetFaultInjector(nil)
	if fault.hits != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || evidence.recovered != 0 {
		t.Fatalf("rowless recovery over a failed proof = %v after %d failed proofs and %d recoveries; want uncertain durability and no recovery", err, fault.hits, evidence.recovered)
	}
}

// lastInspectionProof fails the inspection journal barrier numbered fail; a
// negative fail only counts.
type lastInspectionProof struct {
	faultfixture.BaseFaultInjector
	fail int
	seen int
}

func (f *lastInspectionProof) OnDirBarrier(path string) error {
	if !strings.Contains(path, string(filepath.Separator)+"inspections"+string(filepath.Separator)) {
		return nil
	}
	f.seen++
	if f.seen == f.fail {
		return errors.New("injected inspection journal proof failure")
	}
	return nil
}

// An ended inspection whose terminal evidence could not be proven durable is
// uncertain, never invalid evidence: the retry repeats the proof and accepts
// the same evidence.
func TestEndedInspectionEvidenceKeepsAFailedProofUncertain(t *testing.T) {
	fixture := supervisorrowfixture.NewCustodyCleanupFixture(t)
	job := endedInspection(fixture, t, "a", 7, inspectioncontract.Binding{})
	cleanup := NewCleanup(&scriptedInspectionEvidence{}, absentWorkspace)
	inspect := func(fault taskdir.FaultInjector) error {
		fixture.Store.SetFaultInjector(fault)
		defer fixture.Store.SetFaultInjector(nil)
		return cleanup.inspectEndedJob(t.Context(), fixture.Store, fixture.Legacy, job, endedTaskPublished, scanread.Record, nil)
	}
	counted := &lastInspectionProof{fail: -1}
	if err := inspect(counted); err != nil || counted.seen == 0 {
		t.Fatalf("ended inspection with valid evidence = %v after %d proofs", err, counted.seen)
	}
	// The terminal evidence is the last journal record the inspection proves.
	err := inspect(&lastInspectionProof{fail: counted.seen})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("ended inspection over a failed evidence proof = %v; want uncertain durability alone", err)
	}
	if err = inspect(nil); err != nil {
		t.Fatalf("ended inspection after the proof recovered = %v", err)
	}
}
