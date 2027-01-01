package terminalevent

import (
	"errors"
	"testing"

	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/testutil/commandhold"
)

func TestInspectionTerminalReconciliationRetainsOnePendingProbe(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	client, logPath := supervisorfixtureinspection.NewBlockingSupervisor(t, store.RootID)
	release := commandhold.Hold(t, logPath)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, client)
	_, current, err := Current(t.Context(), operation, client, 7)
	pending := admissionruntimefixture.AssertRetainedInspectionPending(t, err)
	t.Cleanup(func() {
		release()
		admissionruntimefixture.DrainInspectionPending(t, pending)
	})
	if current || !errors.Is(err, queueprotocol.ErrInFlight) {
		t.Fatalf("unfinished terminal probe changed reconciliation: current=%t err=%v", current, err)
	}
	admissionpollfixture.RequireCommandCount(t, logPath, 1)
}
