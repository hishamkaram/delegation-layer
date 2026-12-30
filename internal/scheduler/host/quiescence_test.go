package host

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/control"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/retentionfixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Arm only after observing a completed cycle. The next checkpoint is the
// transfer. Hold its writer inside the real transaction through shutdown.
type transferGate struct {
	faultfixture.BaseFaultInjector
	armed   atomic.Bool
	writes  atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (g *transferGate) OnStageBarrier(path string) error {
	if g.armed.Load() && filepath.Base(path) == taskdir.SchedulerRetentionName && g.writes.Add(1) == 1 {
		close(g.entered)
		<-g.release
	}
	return nil
}

func TestShutdownJoinsRetentionTransfer(t *testing.T) {
	t.Run("explicit_stop", func(t *testing.T) { shutdownDuringTransfer(t, interrupt.ErrRequested, true) })
	t.Run("session_loss", func(t *testing.T) { shutdownDuringTransfer(t, interrupt.ErrTerminated, false) })
}

func shutdownDuringTransfer(t *testing.T, cause error, explicit bool) {
	t.Helper()
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	script := retentionfixture.NewScriptedRetention()
	config.Retention = retentionRequest(script, "30d", true)
	gate := &transferGate{entered: make(chan struct{}), release: make(chan struct{})}
	config.Store.SetFaultInjector(gate)
	t.Cleanup(func() { config.Store.SetFaultInjector(nil) })
	unblock := sync.OnceFunc(func() { close(gate.release) })
	ending := make(chan struct{})
	config.Upgrade = &Upgrade{
		Pending: func(string) (bool, error) { return gate.armed.Load(), nil },
		Restart: func(string) { t.Error("shutdown requested re-entry") },
		Interrupted: func(ctx context.Context) bool {
			close(ending)
			return interrupt.Requested(ctx)
		},
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan error, 1)
	joined := make(chan struct{})
	t.Cleanup(func() { cancel(nil); unblock(); hostgate.Receive(t, joined) })
	go func() { defer close(joined); done <- Serve(ctx, config) }()
	hostgate.Receive(t, script.Started)
	script.Results <- hostretention.Run{Outcome: hostretention.Completed}
	eventuallyRetention(t, query, func(st hostretention.Status) bool { return st.State == hostretention.Idle })
	eventuallyStatus(t, query, func(st protocol.Status) bool { return st.Ready })
	epoch, present, err := journal.ReadLatest(t.Context(), query.Store, query.Store.RootID())
	if err != nil || !present {
		t.Fatalf("missing host: %v", err)
	}
	gate.armed.Store(true)
	sendUpgradeControl(t, t.Context(), epoch, "upgrade-pause")
	hostgate.Receive(t, gate.entered)
	requireTransferPending(t, epoch)
	cancel(cause)
	hostgate.Receive(t, ending)
	// An explicit stop must write its fence under the same journal lock.
	// Session loss goes directly to the join and must still answer controls.
	if !explicit {
		requireTransferPending(t, epoch)
	}
	unblock()
	if err = hostgate.Receive(t, done); err != nil || gate.writes.Load() != 1 || len(script.Started) != 0 {
		t.Fatalf("shutdown: %v transfers=%d extra cycles=%d", err, gate.writes.Load(), len(script.Started))
	}
	assertLeasesFree(t, config)
	checkTransferStop(t, query, epoch, explicit)
}

func requireTransferPending(t *testing.T, epoch journal.Epoch) {
	t.Helper()
	reply, err := control.Contact(t.Context(), epoch, "status")
	if err != nil || reply.Status.State != "pausing" || reply.Status.Child != nil || reply.Status.Ready {
		t.Fatalf("unfinished transfer: %+v %v", reply.Status, err)
	}
}

func checkTransferStop(t *testing.T, query hostclient.Query, epoch journal.Epoch, explicit bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	stopped, err := journal.StopRequested(ctx, query.Store, epoch)
	if err != nil || stopped != explicit {
		t.Fatalf("stop intent: got %t, want %t, err %v", stopped, explicit, err)
	}
	if explicit {
		result, err := journal.AwaitStoppedFence(ctx, query.Store, epoch)
		if err != nil || !result.Accepted {
			t.Fatalf("missing verified closure for stopped host: %+v %v", result, err)
		}
	}
}
