package closure

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// auxiliaryDurableTestRecords answers a durable load as an acting handle
// does, or refuses it as a report handle does.
type auxiliaryDurableTestRecords struct {
	*durableClosureTestRecords
	report bool
}

func (r *auxiliaryDurableTestRecords) LoadDurableLifetimeEvidenceContext(ctx context.Context, accept lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error) {
	if r.report {
		return taskdir.Durable[lifetimeclosure.LifetimeEvidence]{}, taskdir.ErrReportLifetime
	}
	return r.durableClosureTestRecords.LoadDurableLifetimeEvidenceContext(ctx, accept)
}

func newAuxiliaryDurableTestRecords(t *testing.T, fenceOnly bool) *auxiliaryDurableTestRecords {
	t.Helper()
	records := &auxiliaryDurableTestRecords{durableClosureTestRecords: &durableClosureTestRecords{closureTestRecords: newClosureTestRecords(t, lifetimerecord.LifetimeOwnerWorkspace)}}
	if fenceOnly {
		// No worker wait: the native lifetime is pending, so only the
		// unlaunched fence can close it.
		records.evidence.WorkerWait = nil
		records.fence = &lifetimerecord.LifetimeUnlaunchedRecord{
			SchemaVersion: task.SchemaVersion, RootID: records.evidence.Intent.RootID, TaskID: records.evidence.Intent.TaskID,
			OwnerKind: lifetimerecord.LifetimeOwnerWorkspace, OwnerSHA256: taskdigest.ComputeSHA256([]byte("fenced-owner")),
			Deadline: "2026-10-16T12:00:00Z", Cause: lifetimerecord.LifetimeUnlaunchedCauseDeadlineExpired, ObservedAt: "2026-10-16T12:01:00Z",
		}
	}
	return records
}

// A caller that commits on an auxiliary closure gets a proof only from an
// acting handle whose records were proven durable. A report handle and a
// failed proof each yield no usable proof, for a closed native lifetime and
// for one closed only by its unlaunched fence.
func TestDurableAuxiliaryClosureProofRequiresProvenRecords(t *testing.T) {
	for _, shape := range []struct {
		name      string
		fenceOnly bool
	}{{"native closed", false}, {"fence only", true}} {
		t.Run(shape.name, func(t *testing.T) {
			records := newAuxiliaryDurableTestRecords(t, shape.fenceOnly)
			durable, err := ReadDurableAuxiliaryClosureProof(t.Context(), records)
			proof, proofErr := durable.Proof()
			if err != nil || proofErr != nil || !proof.Closed() || (proof.UnlaunchedSHA256() != "") != shape.fenceOnly {
				t.Fatalf("acting proof = %+v, %v/%v; want a closed %s proof", proof, err, proofErr, shape.name)
			}

			records = newAuxiliaryDurableTestRecords(t, shape.fenceOnly)
			records.report = true
			durable, err = ReadDurableAuxiliaryClosureProof(t.Context(), records)
			if _, proofErr = durable.Proof(); !errors.Is(err, taskdir.ErrReportLifetime) || !errors.Is(proofErr, task.ErrInvalidPermit) {
				t.Fatalf("report-handle proof = %v, %v; want a report refusal and no proof", err, proofErr)
			}

			records = newAuxiliaryDurableTestRecords(t, shape.fenceOnly)
			if shape.fenceOnly {
				records.fenceErr = prooferr.ErrUncertainDurability
			} else {
				records.acknowledgeErr = prooferr.ErrUncertainDurability
			}
			durable, err = ReadDurableAuxiliaryClosureProof(t.Context(), records)
			if _, proofErr = durable.Proof(); !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(proofErr, task.ErrInvalidPermit) {
				t.Fatalf("failed-proof closure = %v, %v; want uncertain durability and no proof", err, proofErr)
			}
		})
	}

	// The contradiction the passive reader reports is kept.
	records := newAuxiliaryDurableTestRecords(t, true)
	records.evidence.WorkerWait = newClosureTestRecords(t, lifetimerecord.LifetimeOwnerWorkspace).evidence.WorkerWait
	if _, err := ReadDurableAuxiliaryClosureProof(t.Context(), records); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("fence beside a closed native lifetime = %v, want an evidence fault", err)
	}
}

// pendingWithFaultRecords reports the native closure as pending joined with an
// independent fault of the transaction that read it.
type pendingWithFaultRecords struct {
	*auxiliaryDurableTestRecords
	fault error
}

func (r *pendingWithFaultRecords) LoadDurableLifetimeEvidenceContext(context.Context, lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error) {
	return taskdir.Durable[lifetimeclosure.LifetimeEvidence]{}, errors.Join(ErrProofPending, r.fault)
}

// A pending verdict joined with another fault is that fault: the fence never
// replaces it with a closure, and the fault is returned to the caller.
func TestAuxiliaryClosureKeepsAFaultBesidePending(t *testing.T) {
	unlock := errors.New("injected failed unlock")
	records := &pendingWithFaultRecords{auxiliaryDurableTestRecords: newAuxiliaryDurableTestRecords(t, true), fault: unlock}
	durable, err := ReadDurableAuxiliaryClosureProof(t.Context(), records)
	if _, proofErr := durable.Proof(); !errors.Is(err, unlock) || !errors.Is(proofErr, task.ErrInvalidPermit) || records.fenceReads != 0 {
		t.Fatalf("pending beside a failed unlock = %v, proof %v after %d fence reads; want the unlock fault, no proof and no fence read", err, proofErr, records.fenceReads)
	}
	if ProofPendingOnly(errors.Join(ErrProofPending, unlock)) || !ProofPendingOnly(errors.Join(ErrProofPending, ErrProofPending)) || ProofPendingOnly(nil) {
		t.Fatal("ProofPendingOnly must hold only when every cause is a pending closure")
	}
}
