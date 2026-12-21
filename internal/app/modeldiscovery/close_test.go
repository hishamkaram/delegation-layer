package modeldiscovery

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/routingcleanup"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestModelDiscoveryCleanupRetainsRoutingStore(t *testing.T) {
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
	cause := errors.Join(errors.New("earlier independent cause"), cleanup)
	if err = CloseStore(cause, store); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("model discovery lost cleanup cause: %v", err)
	}
	if _, pinErr := store.PinRootContext(t.Context()); pinErr != nil {
		t.Fatalf("model discovery closed routed cleanup Store: %v", pinErr)
	}
	if err = CloseStore(cause, other); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if _, pinErr := other.PinRootContext(t.Context()); !errors.Is(pinErr, os.ErrClosed) {
		t.Fatalf("model discovery retained a different Store handle: %v", pinErr)
	}
	// This is a settled test view; the real routing error retains failed owners.
	cleanup.Settle()
	if err = CloseStore(cause, store); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if _, pinErr := store.PinRootContext(t.Context()); !errors.Is(pinErr, os.ErrClosed) {
		t.Fatalf("model discovery retained settled view: %v", pinErr)
	}
}
