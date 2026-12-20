package inspectionclient_test

import (
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/staged"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
)

func TestStagedAuxiliaryRecoveryPreservesPendingBeforeRaceFallback(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	bound, logPath, _ := runtimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := pollfixture.NewInspectionPollTestOperation(t, store, bound)
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	pollfixture.WriteInspectionPollTestStatus(t, statusPath, operation, false)
	observation, err := bound.ReconcileInspection(t.Context(), operation.Request().SupervisorIdentity())
	if err != nil || !observation.Matched {
		t.Fatalf("prepare exact queue observation: %+v %v", observation, err)
	}
	observation.Job.State = queueprotocol.StateStashed
	released := make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	defer release()
	var statuses atomic.Int32
	client := runtimefixture.NewObservedInspectionTestClient(t, bound, logPath, 50*time.Millisecond, func(event queueprotocol.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") && statuses.Add(1) == 1 {
			<-released
		}
	})
	readbacks := 0
	_, err = staged.RecoverStagedAuxiliaryObservationChecked(t.Context(), client, store.Root, observation,
		func(current queueobservation.InspectionObservation) error {
			return operation.RecordReceiptContext(t.Context(), current.Job.ID)
		},
		func(int64) error { readbacks++; return nil }, nil, operation.CheckLaunchPermission)
	pending := runtimefixture.AssertRetainedInspectionPending(t, err)
	if readbacks != 0 {
		t.Errorf("pending command reached completed-race receipt fallback %d times", readbacks)
	}
	if err = client.CloseAfterPending(err); err != nil {
		t.Errorf("pending client cleanup failed: %v", err)
	}
	release()
	runtimefixture.DrainInspectionPending(t, pending)
	if got := statuses.Load(); got != 1 {
		t.Fatalf("pending recovery started %d observations, want one", got)
	}
}
