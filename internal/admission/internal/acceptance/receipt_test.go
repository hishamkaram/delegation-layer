package acceptance

import (
	"errors"
	"os"
	"testing"

	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestAcceptInspectionObservationRefusesMissingDurableReceipt(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, _, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	identity := operation.Request().SupervisorIdentity()
	label := identity.Label()
	job := queuestatus.Job{ID: 7, Label: &label, Group: operation.Request().Group, State: queueprotocol.StateRunning}

	facts, ended, err := acceptInspectionObservation(t.Context(), operation, nil, &identity, job)
	if facts != nil || ended || !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("queue-only inspection acceptance = facts=%s ended=%t err=%v", facts, ended, err)
	}
	if identity.NumericTaskID != nil {
		t.Fatalf("queue-only inspection mutated identity: %+v", identity)
	}
	if _, err = operation.ReceiptContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("queue observation created inspection receipt: %v", err)
	}
}
