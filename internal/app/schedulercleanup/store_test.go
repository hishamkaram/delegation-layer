package schedulercleanup

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/routingcleanup"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestSchedulerObservationCleanupRetainsRoutingStore(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	other, err := taskdir.OpenStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := errors.Join(store.Close(), other.Close()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	cleanup := routingcleanup.New(store, os.ErrPermission)
	resultErr := errors.Join(errors.New("earlier independent cause"), cleanup)
	state := schedulerruntime.TaskState{Observation: scheduleoccurrence.Observation{ObservedAt: time.Unix(1, 0).UTC()}}
	CloseObservation(&state, &resultErr, store)
	if _, pinErr := store.PinRootContext(t.Context()); pinErr != nil {
		t.Fatalf("scheduler closed routed cleanup's borrowed Store: %v", pinErr)
	}
	if state.Observation.ObservedAt.IsZero() || !errors.Is(resultErr, os.ErrPermission) {
		t.Fatal("scheduler lost the observation or cleanup cause")
	}
	CloseObservation(&state, &resultErr, other)
	if _, pinErr := other.PinRootContext(t.Context()); !errors.Is(pinErr, os.ErrClosed) {
		t.Fatalf("scheduler retained an unrelated handle for the same root: %v", pinErr)
	}
	// No native actor is involved: this control represents a settled error view.
	cleanup.Settle()
	CloseObservation(&state, &resultErr, store)
	if _, pinErr := store.PinRootContext(t.Context()); !errors.Is(pinErr, os.ErrClosed) {
		t.Fatalf("scheduler retained a settled cleanup view: %v", pinErr)
	}
}
