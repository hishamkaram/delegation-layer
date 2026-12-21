package acceptance

import (
	"errors"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestWorkerObservationsKeepAnUnprovenAbsenceUncertain(t *testing.T) {
	t.Run("worker success observation", func(t *testing.T) {
		store, operation, job := prooffixture.Incomplete(t)
		allow := observationProofAllowance(t, store, operation, job)
		identity := operation.Request().SupervisorIdentity()
		clear := prooffixture.FailProofs(t, store, allow)
		facts, terminal, err := acceptInspectionObservation(t.Context(), operation, nil, &identity, job)
		// A failed proof is no terminal observation: a terminal result would
		// let the caller request queue maintenance over unproven evidence.
		prooffixture.RequireUncertainOnly(t, err)
		if facts != nil || terminal {
			t.Fatalf("worker success over an unproven completion absence = %s, %t, %v; want uncertain durability and no terminal result", facts, terminal, err)
		}
		clear()
		identity = operation.Request().SupervisorIdentity()
		if facts, terminal, err = acceptInspectionObservation(t.Context(), operation, nil, &identity, job); facts != nil || terminal || err != nil {
			t.Fatalf("worker success retry = %s, %t, %v; want the proven absent completion retried", facts, terminal, err)
		}
	})
	t.Run("worker failure observation", func(t *testing.T) {
		store, operation, job := prooffixture.Incomplete(t)
		job.Succeeded = false
		allow := observationProofAllowance(t, store, operation, job)
		identity := operation.Request().SupervisorIdentity()
		clear := prooffixture.FailProofs(t, store, allow)
		facts, terminal, err := acceptInspectionObservation(t.Context(), operation, nil, &identity, job)
		prooffixture.RequireUncertainOnly(t, err)
		if facts != nil || terminal {
			t.Fatalf("worker failure over an unproven exit record = %s, %t, %v; want uncertain durability and no terminal result", facts, terminal, err)
		}
		clear()
		identity = operation.Request().SupervisorIdentity()
		if facts, terminal, err = acceptInspectionObservation(t.Context(), operation, nil, &identity, job); facts != nil || !terminal || !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) {
			t.Fatalf("worker failure retry = %s, %t, %v; want the proven unavailable worker", facts, terminal, err)
		}
	})
}

// observationProofAllowance counts the proofs of the receipt requirement and
// the recorded-facts decision that precede a worker observation, so only the
// observation's own proof fails after them.
func observationProofAllowance(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation, job queuestatus.Job) int {
	t.Helper()
	return prooffixture.ProofsOf(t, store, func() error {
		if err := inspectionqueue.RequireInspectionReceipt(t.Context(), operation, job.ID); err != nil {
			return err
		}
		_, _, _, err := inspectionproof.RecordedInspectionFacts(t.Context(), operation)
		return err
	})
}
