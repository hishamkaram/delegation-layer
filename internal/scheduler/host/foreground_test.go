package host

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
)

func TestForegroundRunFencesOlderManagedHostReceipt(t *testing.T) {
	config := testConfig(t, "hold")
	process := startHostFixture(t, config)
	query := queryFor(t, config)
	old := eventuallyStatus(t, query, func(status protocol.Status) bool { return status.Ready })
	stopped, err := hostclient.Stop(t.Context(), query)
	if err != nil || !stopped.Stopped {
		t.Fatalf("initial host stop: %+v %v", stopped, err)
	}
	hostgate.Receive(t, process.done)
	lease, err := AcquireHostLease(t.Context(), config.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	foreground, err := lease.AnnounceForeground(t.Context(), config.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := foreground.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	execution, err := scheduler.AcquireOwnerLease(t.Context(), config.Store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := execution.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	assertForegroundActive(t, query, old.Epoch)
	if err = execution.Close(); err != nil {
		t.Fatal(err)
	}
	if err = foreground.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	after, err := hostclient.Observe(t.Context(), query)
	if err != nil || after.State != "no_host_observed" {
		t.Fatalf("finished foreground run remained active: %+v %v", after, err)
	}
}

func assertForegroundActive(t *testing.T, query hostclient.Query, oldEpoch string) {
	t.Helper()
	status, err := hostclient.Observe(t.Context(), query)
	if err != nil || status.State != "foreground" || status.Epoch == oldEpoch {
		t.Fatalf("foreground did not replace the old receipt: %+v %v", status, err)
	}
	stopped, err := hostclient.Stop(t.Context(), query)
	if !errors.Is(err, protocol.ErrPending) || stopped.Accepted || stopped.Stopped || stopped.Status.State != "foreground" {
		t.Fatalf("old receipt falsely stopped foreground run: %+v %v", stopped, err)
	}
}
