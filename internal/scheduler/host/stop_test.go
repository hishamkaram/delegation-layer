package host

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	hoststop "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/stop"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/barrierfixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/stopassert"
	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/jonboulle/clockwork"
)

func TestHostStopRecoversAcknowledgementFromExactDurableFence(t *testing.T) {
	config := testConfig(t, "hold")
	process := startHostFixture(t, config)
	query := queryFor(t, config)
	ready := eventuallyStatus(t, query, func(status protocol.Status) bool { return status.Ready })
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	first, err := hostclient.Stop(ctx, query)
	if err != nil || !first.Accepted || !first.Stopped {
		t.Fatalf("initial fenced stop: %+v %v", first, err)
	}
	hostgate.Receive(t, process.done)
	if process.err != nil {
		t.Fatal(process.err)
	}
	// The endpoint is now gone. A caller whose first acknowledgement was lost
	// must recover the same fence, not redirect to another generation or say
	// that the original stop was not accepted.
	recovered, err := hostclient.Stop(ctx, query)
	if err != nil || !recovered.Accepted || !recovered.Stopped || recovered.Status.Epoch != ready.Epoch {
		t.Fatalf("lost acknowledgement recovery: %+v %v", recovered, err)
	}
	epoch, present, err := hostjournal.ReadLatest(ctx, query.Store, query.Store.RootID())
	if err != nil || !present {
		t.Fatalf("fenced generation: %t %v", present, err)
	}
	fault := errors.New("independent stop protocol fault")
	recovered, err = hoststop.Recover(ctx, query.Store, epoch, hostwire.Response{}, errors.Join(io.EOF, fault))
	if !recovered.Accepted || !recovered.Stopped || !errors.Is(err, fault) {
		t.Fatalf("recovered fence erased a concrete fault: %+v %v", recovered, err)
	}
	assertLeasesFree(t, config)
}

func TestHostStopWaitsForPriorExecutionAndAnswersControls(t *testing.T) {
	config := testConfig(t, "hold")
	execution := holdPriorExecution(t, config)
	process := startHostFixture(t, config)
	cleanupExecutionBeforeHost(t, execution)
	query := queryFor(t, config)
	eventuallyStatus(t, query, func(status protocol.Status) bool {
		return status.LastError == "waiting_for_prior_runtime" && status.Child == nil
	})
	pending, err := stopWithinBudget(t, query)
	stopassert.AcceptedPending(t, pending, err)
	assertStoppingControls(t, query)
	select {
	case <-process.done:
		t.Fatal("host released H while the predecessor still held E")
	default:
	}
	if err = execution.Close(); err != nil {
		t.Fatal(err)
	}
	finished, err := hostclient.Stop(t.Context(), query)
	if err != nil || !finished.Accepted || !finished.Stopped {
		t.Fatalf("released predecessor did not complete stop: %+v %v", finished, err)
	}
	hostgate.Receive(t, process.done)
	if process.err != nil {
		t.Fatal(process.err)
	}
	assertLeasesFree(t, config)
}

func holdPriorExecution(t *testing.T, config Config) *scheduler.OwnerLease {
	t.Helper()
	execution, err := scheduler.AcquireOwnerLease(t.Context(), config.Store)
	if err != nil {
		t.Fatal(err)
	}
	cleanupExecutionBeforeHost(t, execution)
	return execution
}

func cleanupExecutionBeforeHost(t *testing.T, execution *scheduler.OwnerLease) {
	t.Helper()
	t.Cleanup(func() {
		if err := execution.Close(); err != nil {
			t.Error(err)
		}
	})
}

func assertStoppingControls(t *testing.T, query hostclient.Query) {
	t.Helper()
	status, err := hostclient.Observe(t.Context(), query)
	if err != nil || status.State != "stopping" || !status.StopAccepted || status.Ready {
		t.Fatalf("joined stop did not answer controls: %+v %v", status, err)
	}
}

func TestHostAcknowledgedStopSurvivesReadbackFailure(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	if err := query.Store.Close(); err != nil {
		t.Fatal(err)
	}
	epoch := hostjournal.Epoch{RootID: config.Store.RootID, Epoch: "0123456789abcdef0123456789abcdef", Host: protocol.Identity{PID: 1, StartToken: "exact"}}
	response := hostwire.Response{Accepted: true, Status: hostwire.EncodeStatus(protocol.Status{State: "stopping", Epoch: epoch.Epoch, StopAccepted: true})}
	result, err := hoststop.Recover(t.Context(), query.Store, epoch, response, nil)
	if !result.Accepted || result.Stopped || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("validated acknowledgement was erased by read failure: %+v %v", result, err)
	}
}

func TestRefusedStopRetainsLifecycleReadinessWithoutClaimingInstallationHealth(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	if err := query.Store.Close(); err != nil {
		t.Fatal(err)
	}
	epoch := hostjournal.Epoch{RootID: config.Store.RootID, Epoch: "0123456789abcdef0123456789abcdef", Host: protocol.Identity{PID: 1, StartToken: "exact"}}
	response := hostwire.Response{Status: hostwire.Status{State: "ready", Ready: true, Epoch: epoch.Epoch}}
	result, err := hoststop.Recover(t.Context(), query.Store, epoch, response, errors.New("stop refused"))
	if err == nil || result.Accepted || result.Status.Ready || !result.Status.HostReady || result.Status.Health != nil {
		t.Fatalf("refused stop confused lifecycle and installation readiness: %+v %v", result, err)
	}
}

// stopWithinBudget stops a host whose closure cannot be proven, so every call
// lasts until its deadline. Repeating an accepted stop changes nothing.
func stopWithinBudget(t *testing.T, query hostclient.Query) (result protocol.StopResult, err error) {
	t.Helper()
	for budget := range hanglimit.Budgets {
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		result, err = hostclient.Stop(ctx, query)
		cancel()
		if result.Accepted || !errors.Is(err, context.DeadlineExceeded) {
			break
		}
	}
	return result, err
}

func TestHostDeathBeforeClosureReceiptKeepsAcceptedStopPending(t *testing.T) {
	config := testConfig(t, "hold")
	execution := holdPriorExecution(t, config)
	process := startHostFixture(t, config)
	cleanupExecutionBeforeHost(t, execution)
	query := queryFor(t, config)
	eventuallyStatus(t, query, func(status protocol.Status) bool {
		return status.LastError == "waiting_for_prior_runtime" && status.Child == nil
	})
	pending, err := stopWithinBudget(t, query)
	stopassert.AcceptedPending(t, pending, err)
	epoch, present, err := hostjournal.ReadLatest(t.Context(), query.Store, query.Store.RootID())
	if err != nil || !present {
		t.Fatalf("stopping generation: %t %v", present, err)
	}
	pinLostHostEndpoint(t, process, epoch.Endpoint)
	if _, err = process.control.Write([]byte{'x'}); err != nil {
		t.Fatal(err)
	}
	hostgate.Receive(t, process.done)
	var exit *exec.ExitError
	if !errors.As(process.err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("fixture did not take abrupt exit: %v", process.err)
	}
	recovered, err := stopWithinBudget(t, query)
	stopassert.AcceptedPending(t, recovered, err)
}

// Stop sends its request to the host the latest epoch record names. With that
// record unproven no request is sent: the host keeps serving and reports no
// accepted stop. Once the proof succeeds the same stop is accepted.
func TestStopProvesTheEpochBeforeContactingItsHost(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	done := runLocalHost(t, config, clockwork.NewRealClock())
	eventuallyStatus(t, query, func(status protocol.Status) bool { return status.Ready })

	fault := &prooffixture.ProofFault{Directory: filepath.Join(config.Store.Root, "scheduler-host"), Armed: true}
	query.Store.SetFaultInjector(fault)
	t.Cleanup(func() { query.Store.SetFaultInjector(nil) })
	refused, err := hostclient.Stop(t.Context(), query)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || refused != (protocol.StopResult{}) || fault.Refused != 1 {
		t.Fatalf("stop over an unproven epoch = %+v, %v after %d refused proofs; want uncertain durability, no result, one proof", refused, err, fault.Refused)
	}
	if status, observeErr := observeCompletedInstallation(t.Context(), query); observeErr != nil || !status.Ready || status.StopAccepted {
		t.Fatalf("host after the refused stop = %+v, %v; want it serving with no accepted stop", status, observeErr)
	}
	fault.Armed = false
	// This host runs inside the test process, which never becomes absent, so
	// the proven stop is accepted and its completion stays pending.
	stopped, err := stopWithinBudget(t, query)
	if !stopped.Accepted || !errors.Is(err, protocol.ErrPending) {
		t.Fatalf("stop over a proven epoch = %+v, %v; want an accepted stop pending process absence", stopped, err)
	}
	if err = hostgate.Receive(t, done); err != nil {
		t.Fatal(err)
	}
}

// Host status and retention status are reports: over a reader whose every
// barrier fails they still answer and issue none. Stop acts, and is refused.
func TestHostStatusReportsIssueNoBarrier(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	done := runLocalHost(t, config, clockwork.NewRealClock())
	eventuallyStatus(t, query, func(status protocol.Status) bool { return status.Ready })
	fault := &barrierfixture.All{}
	query.Store.SetFaultInjector(fault)
	status, err := observeCompletedInstallation(t.Context(), query)
	if err != nil || !status.Ready {
		t.Fatalf("status over failing barriers = %+v, %v; want the ready host", status, err)
	}
	if _, err = hostclient.ObserveRetention(t.Context(), query); errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("retention status failed on a proof: %v", err)
	}
	if fault.Count() != 0 {
		t.Fatalf("status reports issued %d barriers, want none", fault.Count())
	}
	// The same reader refuses a caller that acts: the fault is live.
	if _, err = hostclient.Stop(t.Context(), query); !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Count() == 0 {
		t.Fatalf("stop over failing barriers = %v after %d barriers; want uncertain durability", err, fault.Count())
	}
	query.Store.SetFaultInjector(nil)
	if stopped, stopErr := stopWithinBudget(t, query); !stopped.Accepted || !errors.Is(stopErr, protocol.ErrPending) {
		t.Fatalf("stop over working barriers = %+v, %v; want an accepted stop", stopped, stopErr)
	}
	if err = hostgate.Receive(t, done); err != nil {
		t.Fatal(err)
	}
}
