package host

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/installationfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	hostcontrol "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/control"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"

	"github.com/jonboulle/clockwork"
)

func TestHostInstallationChangesPreserveLifecycleAndLegacyControls(t *testing.T) {
	for _, change := range []string{"missing", "replaced"} {
		t.Run(change, func(t *testing.T) {
			config := testConfig(t, "hold")
			config.RunnerExecutable = installationfixture.InstalledRunner(t)
			done := runLocalHost(t, config, clockwork.NewFakeClock())
			query := queryFor(t, config)
			before := eventuallyStatus(t, query, func(s protocol.Status) bool { return s.Ready })
			if !before.HostReady || before.Health == nil || before.Health.State != "available" {
				t.Fatalf("missing installation baseline: %+v", before)
			}
			reason := installationfixture.ChangeInstalledRunner(t, config.RunnerExecutable, change)
			after, err := observeCompletedInstallation(t.Context(), query)
			assertInstallationDegraded(t, before, after, reason, err)
			assertLegacyHostReady(t, query)
			stopLocal(t, query, done)
			assertLeasesFree(t, config)
		})
	}
}

func TestHostStalledInstallationProbeKeepsControlsAndOwnsShutdown(t *testing.T) {
	config := testConfig(t, "hold")
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	// Register release after the host cleanup so LIFO cleanup unblocks I/O first.
	var calls atomic.Int32
	stat := func(path string) (os.FileInfo, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return os.Stat(path)
	}
	done := runLocalHostWithStat(t, config, clockwork.NewFakeClock(), stat)
	t.Cleanup(unblock)
	hostgate.Receive(t, entered)
	query := queryFor(t, config)
	observed := eventuallyStatus(t, query, func(s protocol.Status) bool { return s.HostReady })
	if observed.State != "degraded" || observed.Fault || observed.Ready || observed.Health == nil || observed.Health.State != "unknown" || observed.Health.Reason != "installation_probe_pending" {
		t.Fatalf("blocked probe claimed readiness: %+v", observed)
	}
	if calls.Load() != 1 {
		t.Fatalf("blocked probe spawned additional I/O: %d", calls.Load())
	}
	assertProbeStopPending(t, config, query)
	select {
	case hostErr := <-done:
		t.Fatalf("host abandoned owned probe: %v", hostErr)
	default:
	}
	unblock()
	if hostErr := hostgate.Receive(t, done); hostErr != nil {
		t.Fatal(hostErr)
	}
	assertLeasesFree(t, config)
}

func assertLegacyHostReady(t *testing.T, query hostclient.Query) {
	t.Helper()
	epoch, present, err := hostjournal.ReadLatest(t.Context(), query.Store, query.Store.RootID())
	if err != nil || !present {
		t.Fatalf("epoch: %t %v", present, err)
	}
	legacy, err := hostcontrol.Contact(t.Context(), epoch, "status")
	if err != nil || !legacy.Status.Ready || legacy.Status.State != "ready" {
		t.Fatalf("strict legacy status changed: %+v err=%v", legacy, err)
	}
}

func assertProbeStopPending(t *testing.T, config Config, query hostclient.Query) {
	t.Helper()
	epoch, present, err := hostjournal.ReadLatest(t.Context(), query.Store, query.Store.RootID())
	if err != nil || !present {
		t.Fatalf("epoch: %t %v", present, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	response, err := hostcontrol.Contact(ctx, epoch, "stop")
	if err != nil || !response.Accepted {
		t.Fatalf("stop was blocked by installation I/O: %+v %v", response, err)
	}
	stopping, err := hostclient.Observe(ctx, query)
	if err != nil || stopping.State != "stopping" || stopping.Ready || !stopping.StopAccepted || stopping.Health == nil || stopping.Health.State != "unknown" {
		t.Fatalf("pending shutdown was not control-responsive: %+v %v", stopping, err)
	}
	assertHostLeaseHeld(t, ctx, config)
}

func assertHostLeaseHeld(t *testing.T, ctx context.Context, config Config) {
	t.Helper()
	lease, leaseErr := AcquireHostLease(ctx, config.Store)
	if lease != nil {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("H released before probe join")
	}
	if !errors.Is(leaseErr, task.ErrLockBusy) {
		t.Fatalf("unexpected H observation: %v", leaseErr)
	}
}

func assertInstallationDegraded(t *testing.T, before, after protocol.Status, reason string, err error) {
	t.Helper()
	if err != nil || !after.HostReady || after.Ready || after.Fault || after.State != "degraded" || after.LastError != reason || after.Health == nil || after.Health.Role != "delegate_run" || after.Attempt != before.Attempt || after.Child == nil || *after.Child != *before.Child {
		t.Fatalf("installation change lost readiness or lifecycle distinction: %+v err=%v", after, err)
	}
}
