package pueue

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/maintenancewake"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/transporttest"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type privateTerminalTriggerScenario struct {
	fixture         supervisorfixture.Paths
	client          *Client
	base            string
	startedPath     string
	releasePath     string
	commandObserved chan struct{}
	statusCommands  atomic.Int64
	removeCommands  atomic.Int64
	releaseOnce     sync.Once
}

type requestedPrivateMaintenanceResult struct {
	generation uint64
	started    bool
	err        error
}

type requestedPrivateMaintenanceBatch struct {
	results        <-chan requestedPrivateMaintenanceResult
	requestsDone   <-chan struct{}
	contendersDone <-chan struct{}
	release        func()
}

func TestPrivateMaintenanceProbeSkipsBusyTransitionAndCleansAfterRelease(t *testing.T) {
	testPrivateMaintenanceProbe(t, WithBootstrapLock)
}

func TestPrivateMaintenanceCoalescesConcurrentTerminalTriggers(t *testing.T) {
	testPrivateTerminalTriggerCoalescing(t, "maintenance", func(client *Client) {
		client.MaintainPrivateQueue(t.Context())
	}, 2, 1)
}

func TestPrivateMaintenanceRetriesApplicationSettlingPlan(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	var authorizations atomic.Int64
	client.options.SuccessfulCleanupAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		if authorizations.Add(1) == 1 {
			return PrivateQueueCleanupPlan{Settling: true}, nil
		}
		return PrivateQueueCleanupPlan{RemoveIDs: []int64{0}}, nil
	}
	startPrivateMaintenancePass(t, client, func() {}).requireCompleted(t)
	if got := authorizations.Load(); got != 2 {
		t.Fatalf("settling cleanup authorization calls=%d want=2", got)
	}
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	if removed := string(fixturefiles.Read(t, filepath.Join(base, "test-kill-task-id"))); removed != "0\n" {
		t.Fatalf("settled maintenance removed unexpected numeric targets: %q", removed)
	}
}

func TestPrivateMaintenanceReleasesQueueIdentityWhileSettling(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	firstAuthorization := make(chan struct{})
	leaseEntered := make(chan struct{})
	leaseRelease := make(chan struct{})
	releaseLease := sync.OnceFunc(func() { close(leaseRelease) })
	var authorizations atomic.Int64
	client.options.SuccessfulCleanupAuthorizer = func(ctx context.Context, _ string, _ supervisorref.SupervisorRef, _ []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		if authorizations.Add(1) == 1 {
			close(firstAuthorization)
			select {
			case <-leaseEntered:
			case <-ctx.Done():
				return PrivateQueueCleanupPlan{}, ctx.Err()
			}
			return PrivateQueueCleanupPlan{Settling: true}, nil
		}
		select {
		case <-leaseEntered:
			return PrivateQueueCleanupPlan{RemoveIDs: []int64{0}}, nil
		default:
			return PrivateQueueCleanupPlan{Settling: true}, nil
		}
	}

	// The synchronization channels, not wall time, prove that maintenance
	// releases queue identity while settling. The derived pass budget bounds
	// every wait.
	pass := startPrivateMaintenancePass(t, client, releaseLease)
	pass.awaitBeforeCompletion(t, firstAuthorization, "cleanup authorization")
	var leaseErr error
	leaseDone := make(chan struct{})
	t.Cleanup(func() {
		releaseLease()
		<-leaseDone
	})
	go func() {
		defer close(leaseDone)
		leaseErr = client.withPrivateQueueIdentityLease(pass.ctx, func(context.Context) error {
			close(leaseEntered)
			<-leaseRelease
			return nil
		})
	}()

	pass.awaitBeforeCompletion(t, leaseEntered, "queue identity lease entry during settlement")
	releaseLease()
	select {
	case <-leaseDone:
	case <-pass.ctx.Done():
		t.Fatalf("released queue identity lease did not return: %v", pass.ctx.Err())
	}
	if leaseErr != nil {
		t.Fatal(leaseErr)
	}
	pass.requireCompleted(t)
	if got := authorizations.Load(); got != 2 {
		t.Fatalf("settling cleanup authorization calls=%d want=2", got)
	}
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	if removed := string(fixturefiles.Read(t, filepath.Join(base, "test-kill-task-id"))); removed != "0\n" {
		t.Fatalf("settled maintenance removed unexpected numeric targets: %q", removed)
	}
}

// MaintainPrivateQueue reports availability. An opportunistic pass whose
// command outlives the caller is deferred and is not resumed by that pass.
func TestPrivateMaintenanceAvailabilityDoesNotImplyRemoval(t *testing.T) {
	owner := newPrivateStatusFixture(t)
	fixture, client := newMaintenanceProbeFixtureAtBase(t, owner)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	removedPath := filepath.Join(base, "test-kill-task-id")
	logOutput := captureMaintenanceProbeLog(t)
	started, release := filepath.Join(owner.base, "status-started"), owner.releasePath
	client.options.Environment = append(os.Environ(), "PRIVATE_STATUS_STARTED="+started, "PRIVATE_STATUS_RELEASE="+release)
	var authorizations atomic.Int64
	client.options.SuccessfulCleanupAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		authorizations.Add(1)
		return PrivateQueueCleanupPlan{RemoveIDs: []int64{0}}, nil
	}
	var eventLock sync.Mutex
	var events []protocol.CommandEvent
	client.options.Observer = func(event protocol.CommandEvent) {
		eventLock.Lock()
		defer eventLock.Unlock()
		events = append(events, event)
	}

	callerContext, cancelCaller := context.WithCancel(t.Context())
	budget, cancelBudget := context.WithTimeout(t.Context(), privateQueueMaintenanceTimeout(client.options.ObservationTimeout))
	defer cancelBudget()
	scope := newTestCallScope(t, client.options)
	scope.cancels = append(scope.cancels, cancelCaller)
	scope.onRelease(func() { releasePrivateStatusOnCleanup(t, release) })
	call := startTestCall(scope, func() privateMaintenanceCallResult {
		return privateMaintenanceCallResult{available: client.MaintainPrivateQueue(callerContext)}
	})
	waitForPrivateFixtureMarker(t, started)
	// The caller leaves while the held status command still owns the pass.
	cancelCaller()
	select {
	case <-call.done:
	case <-budget.Done():
		t.Fatalf("canceled maintenance caller did not return within the derived pass budget: %v", budget.Err())
	}
	if !call.result.available {
		t.Fatal("private maintenance was unavailable")
	}
	fixturefiles.AssertMissing(t, removedPath)
	output := logOutput()
	if strings.Count(output, "terminal supervisor cleanup deferred") != 1 ||
		!strings.Contains(output, context.Canceled.Error()) || !strings.Contains(output, protocol.ErrInFlight.Error()) {
		t.Fatalf("deferred maintenance diagnostic=%q, want one canceled in-flight deferral", output)
	}
	// The pending status command retains the generation lease after return.
	supervisorLeaseTestBlocked(t, fixture.StateRoot, WithBootstrapLock)

	releasePrivateStatus(t, release)
	if err := client.Close(); err != nil {
		t.Fatalf("close after natural maintenance command completion: %v", err)
	}
	supervisorLeaseTestEnters(t, fixture.StateRoot, WithBootstrapLock)
	fixturefiles.AssertMissing(t, removedPath)
	if got := authorizations.Load(); got != 0 {
		t.Fatalf("deferred maintenance authorization calls=%d want=0", got)
	}
	eventLock.Lock()
	observed := append([]protocol.CommandEvent(nil), events...)
	eventLock.Unlock()
	assertDeferredMaintenanceStatusOnly(t, observed)
}

func TestScheduledPrivateMaintenanceCoalescesRequestsAcrossClientsWithoutWaiting(t *testing.T) {
	scenario := newPrivateTerminalTriggerScenario(t, "cross-client-maintenance", true)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	second, err := BindPrivate(ctx, scenario.fixture.ClientPath, scenario.fixture.DaemonPath,
		scenario.fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 10 * time.Second})
	cancel()
	supervisorLeaseTestSettleClient(t, second, err)
	if err != nil {
		t.Fatalf("bind second maintenance client: %v", err)
	}
	second.options = scenario.client.options
	transitionReady, err := TryWithPrivateTransition(t.Context(), scenario.fixture.StateRoot, func() error { return nil })
	if err != nil || !transitionReady {
		t.Fatalf("prepare transition election: acquired=%t err=%v", transitionReady, err)
	}

	if !scenario.client.SchedulePrivateQueueMaintenance(t.Context()) {
		t.Fatal("first private maintenance was not scheduled")
	}
	waitForPrivateFixtureMarker(t, scenario.startedPath)
	transitionCalled := false
	acquired, err := TryWithPrivateTransition(t.Context(), scenario.fixture.StateRoot, func() error {
		transitionCalled = true
		return nil
	})
	if err != nil || !acquired || !transitionCalled {
		t.Fatalf("maintenance blocked required transition election: acquired=%t called=%t err=%v", acquired, transitionCalled, err)
	}
	if !second.SchedulePrivateQueueMaintenance(t.Context()) {
		t.Fatal("second private maintenance was not coalesced")
	}

	secondClosed := make(chan error, 1)
	go func() { secondClosed <- second.Close() }()
	waitForNonOwnerMaintenanceClient(t, secondClosed, "non-owner maintenance contender")
	if got := scenario.statusCommands.Load(); got != 1 {
		t.Fatalf("cross-client maintenance issued %d queue snapshots before release, want one active owner", got)
	}

	scenario.releaseStatus(t)
	if closeErr := scenario.client.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if got := scenario.statusCommands.Load(); got != 4 {
		t.Fatalf("two durable cross-client requests issued %d queue snapshots, want two authorization/revalidation pairs", got)
	}
	if got := scenario.removeCommands.Load(); got != 2 {
		t.Fatalf("two durable cross-client requests issued %d removals, want two fixture removals", got)
	}
}

func TestScheduledPrivateMaintenanceResumesTimedOutCommandAndDrainsWaitingRequest(t *testing.T) {
	scenario := newPrivateTerminalTriggerScenario(t, "scheduled-maintenance", true)
	scenario.client.options.ObservationTimeout = 50 * time.Millisecond
	bindContext, cancelBind := context.WithTimeout(t.Context(), 10*time.Second)
	second, err := BindPrivate(bindContext, scenario.fixture.ClientPath, scenario.fixture.DaemonPath,
		scenario.fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 10 * time.Second})
	cancelBind()
	supervisorLeaseTestSettleClient(t, second, err)
	if err != nil {
		t.Fatalf("bind waiting maintenance client: %v", err)
	}
	second.options = scenario.client.options

	if !scenario.client.SchedulePrivateQueueMaintenance(t.Context()) {
		t.Fatal("first private maintenance was not scheduled")
	}
	waitForPrivateFixtureMarker(t, scenario.startedPath)
	if !second.SchedulePrivateQueueMaintenance(t.Context()) {
		t.Fatal("waiting private maintenance was not scheduled")
	}

	firstClosed := make(chan error, 1)
	secondClosed := make(chan error, 1)
	go func() { firstClosed <- scenario.client.Close() }()
	go func() { secondClosed <- second.Close() }()
	waitForNonOwnerMaintenanceClient(t, secondClosed, "non-owner timed-out maintenance contender")
	select {
	case closeErr := <-firstClosed:
		t.Fatalf("owner close released timed-out maintenance before its child exited: %v", closeErr)
	default:
	}

	scenario.releaseStatus(t)
	waitForPrivateMaintenanceCommands(t, scenario, 4, 2)
	record := waitForPrivateMaintenanceCompletion(t, scenario, firstClosed)
	if got := scenario.statusCommands.Load(); got != 4 {
		t.Fatalf("timed-out owner and waiting request issued %d queue snapshots, want two authorization/revalidation pairs", got)
	}
	if got := scenario.removeCommands.Load(); got != 2 {
		t.Fatalf("timed-out owner and waiting request issued %d removals, want one per durable generation in the immutable fixture", got)
	}
	if record.Requested != 2 || record.Attempted != 2 || record.Completed != 2 {
		t.Fatalf("timed-out maintenance state=%+v, want both requests completed without another callback", record)
	}
}

func TestRequestedPrivateMaintenanceCoalescesBurstWithoutWaiting(t *testing.T) {
	const contenderCount = 200

	scenario := newPrivateTerminalTriggerScenario(t, "requested-maintenance-burst", true)
	ctx := t.Context()
	if generation, err := requestPrivateQueueMaintenance(ctx, scenario.fixture.StateRoot); err != nil || generation != 1 {
		t.Fatalf("initial maintenance generation=%d err=%v, want generation 1", generation, err)
	}

	ownerDone := make(chan bool, 1)
	go func() {
		ownerDone <- scenario.client.RunRequestedPrivateQueueMaintenance(ctx)
	}()
	waitForPrivateFixtureMarker(t, scenario.startedPath)

	batch := startRequestedPrivateMaintenanceContenders(
		ctx,
		scenario.client,
		scenario.fixture.StateRoot,
		contenderCount,
	)
	defer batch.release()
	waitForRequestedPrivateMaintenanceRequests(t, scenario, batch.requestsDone, ownerDone)
	batch.release()
	waitForRequestedPrivateMaintenanceContenders(t, scenario, batch.contendersDone, ownerDone)
	assertRequestedPrivateMaintenanceContenders(t, batch.results, 2, contenderCount+1)
	if got := scenario.statusCommands.Load(); got != 1 {
		t.Fatalf("maintenance burst issued %d queue snapshots before release, want one active owner", got)
	}
	if got := scenario.removeCommands.Load(); got != 0 {
		t.Fatalf("maintenance burst issued %d removals before release, want none", got)
	}
	assertPrivateQueueMaintenanceTestState(t, scenario.base, maintenancewake.Record{
		SchemaVersion: task.SchemaVersion,
		Requested:     contenderCount + 1,
		FullRequested: contenderCount + 1,
	})

	scenario.releaseStatus(t)
	waitForRequestedPrivateMaintenanceOwner(t, ownerDone)
	if err := scenario.client.Close(); err != nil {
		t.Fatal(err)
	}
	if got := scenario.statusCommands.Load(); got != 4 {
		t.Fatalf("maintenance burst issued %d queue snapshots, want two coalesced authorization/revalidation pairs", got)
	}
	if got := scenario.removeCommands.Load(); got != 2 {
		t.Fatalf("maintenance burst issued %d removals, want one per coalesced pass", got)
	}
	assertPrivateQueueMaintenanceTestState(t, scenario.base, maintenancewake.Record{
		SchemaVersion: task.SchemaVersion,
		Requested:     contenderCount + 1,
		Attempted:     contenderCount + 1,
		Completed:     contenderCount + 1,
		FullRequested: contenderCount + 1,
		FullCompleted: contenderCount + 1,
	})
}

func TestScheduledPrivateMaintenanceSharesStableGenerationLease(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = privateTerminalTriggerCleanupAuthorizer
	lease := supervisorLeaseTestHold(t, fixture.StateRoot, WithSupervisorLease)

	if !client.SchedulePrivateQueueMaintenance(t.Context()) {
		t.Fatal("private maintenance was not scheduled")
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- client.Close() }()
	select {
	case closeErr := <-closeDone:
		if closeErr != nil {
			t.Fatal(closeErr)
		}
	case <-time.After(transporttest.HangLimit):
		lease.finish(t)
		t.Fatal("scheduled maintenance starved behind a stable generation lease")
	}
	lease.finish(t)
	base := filepath.Dir(client.Binding().ConfigPath)
	if removed := string(fixturefiles.Read(t, filepath.Join(base, "test-kill-task-id"))); removed != "0\n" {
		t.Fatalf("scheduled maintenance removed unexpected numeric targets: %q", removed)
	}
}

func TestScheduledPrivateMaintenanceWaitsForGenerationTransition(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = privateTerminalTriggerCleanupAuthorizer
	transition := supervisorLeaseTestHold(t, fixture.StateRoot, WithBootstrapLock)

	if !client.SchedulePrivateQueueMaintenance(t.Context()) {
		t.Fatal("private maintenance was not scheduled")
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- client.Close() }()
	select {
	case closeErr := <-closeDone:
		t.Fatalf("scheduled maintenance crossed an active generation transition: %v", closeErr)
	case <-time.After(250 * time.Millisecond):
	}

	transition.finish(t)
	select {
	case closeErr := <-closeDone:
		if closeErr != nil {
			t.Fatal(closeErr)
		}
	case <-time.After(transporttest.HangLimit):
		t.Fatal("scheduled maintenance did not finish after the generation transition")
	}
}

func TestScheduledPrivateMaintenanceWaitsForQueueIdentityLease(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = privateTerminalTriggerCleanupAuthorizer
	scope := newTestCallScope(t, client.options)
	leaseEntered := make(chan struct{})
	leaseRelease, releaseLease := scope.barrier()
	ctx := scope.context()
	lease := startTestCall(scope, func() lockCallResult {
		return lockCallResult{err: client.withPrivateQueueIdentityLease(ctx, func(context.Context) error {
			close(leaseEntered)
			<-leaseRelease
			return nil
		})}
	})
	awaitEntry(scope, leaseEntered, lease, "queue identity lease did not enter")

	if !client.SchedulePrivateQueueMaintenance(t.Context()) {
		t.Fatal("private maintenance was not scheduled")
	}
	closeCall := startTestCall(scope, func() lockCallResult { return lockCallResult{err: client.Close()} })
	select {
	case <-closeCall.done:
		t.Fatalf("scheduled maintenance crossed an active queue identity lease: %v", closeCall.result.err)
	case <-time.After(250 * time.Millisecond):
	}

	releaseLease()
	awaitLockCall(scope, lease, "queue identity lease")
	awaitLockCall(scope, closeCall, "scheduled maintenance after queue identity publication")
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	if removed := string(fixturefiles.Read(t, filepath.Join(base, "test-kill-task-id"))); removed != "0\n" {
		t.Fatalf("scheduled maintenance removed unexpected numeric targets: %q", removed)
	}
}

func TestScheduledPrivateMaintenanceAllowsQueueIdentityLeasesDuringAuthorization(t *testing.T) {
	scenario := newPrivateTerminalTriggerScenario(t, "identity-gate", true)
	// Snapshot preparation now intentionally owns queue identity. Block the
	// actual authorizer, rather than mislabelling a blocked status subprocess.
	scenario.releaseStatus(t)
	authorizationEntered, authorizationRelease := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	releaseAuthorization := func() { releaseOnce.Do(func() { close(authorizationRelease) }) }
	defer releaseAuthorization()
	scenario.client.options.SuccessfulCleanupAuthorizer = func(ctx context.Context, root string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		enteredOnce.Do(func() { close(authorizationEntered) })
		select {
		case <-ctx.Done():
			return PrivateQueueCleanupPlan{}, ctx.Err()
		case <-authorizationRelease:
			return privateTerminalTriggerCleanupAuthorizer(ctx, root, binding, jobs)
		}
	}
	if !scenario.client.SchedulePrivateQueueMaintenance(t.Context()) {
		t.Fatal("private maintenance was not scheduled")
	}
	select {
	case <-authorizationEntered:
	case <-time.After(transporttest.HangLimit):
		t.Fatal("private maintenance did not reach authorization")
	}

	leaseEntered := make(chan struct{})
	leaseDone := make(chan error, 1)
	go func() {
		leaseDone <- scenario.client.withPrivateQueueIdentityLease(t.Context(), func(context.Context) error {
			close(leaseEntered)
			return nil
		})
	}()
	select {
	case <-leaseEntered:
	case <-time.After(transporttest.HangLimit):
		t.Fatal("slow maintenance authorization blocked a new queue identity lease")
	}
	if err := <-leaseDone; err != nil {
		t.Fatal(err)
	}

	releaseAuthorization()
	if closeErr := scenario.client.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	assertPrivateTerminalTriggerRemoved(t, scenario)
}

func TestScheduledPrivateMaintenanceUsesRequestedScope(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		request func(context.Context, string) error
		wantIDs []int64
	}{
		{name: "inspection", request: RequestPrivateCandidateQueueMaintenance, wantIDs: []int64{0}},
		{name: "full", request: RequestPrivateQueueMaintenance, wantIDs: []int64{0, 1, 2}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			testPrivateMaintenanceRequestedScope(t, testCase.request, testCase.wantIDs)
		})
	}
}

func waitForNonOwnerMaintenanceClient(t *testing.T, closed <-chan error, name string) {
	t.Helper()
	select {
	case closeErr := <-closed:
		if closeErr != nil {
			t.Fatalf("%s close: %v", name, closeErr)
		}
	case <-time.After(transporttest.HangLimit):
		t.Fatalf("%s maintenance client did not finish after release", name)
	}
}

func waitForPrivateMaintenanceCompletion(t *testing.T, scenario *privateTerminalTriggerScenario, closed <-chan error) maintenancewake.Record {
	t.Helper()
	watchdog := time.NewTimer(transporttest.HangLimit)
	defer watchdog.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	closedCh := closed
	clientClosed := false
	var last maintenancewake.Record
	for {
		record, err := maintenancewake.Read(scenario.base)
		if err != nil {
			t.Fatal(err)
		}
		last = record
		completed := record.Requested == 2 && record.Attempted == 2 && record.Completed == 2
		if clientClosed && completed {
			return record
		}
		select {
		case closeErr := <-closedCh:
			if closeErr != nil {
				t.Fatalf("timed-out maintenance owner close: %v", closeErr)
			}
			clientClosed = true
			closedCh = nil
		case <-poll.C:
		case <-watchdog.C:
			t.Fatalf("timed-out maintenance owner did not durably complete: client_closed=%t state=%+v", clientClosed, last)
		}
	}
}

func waitForPrivateMaintenanceCommands(t *testing.T, scenario *privateTerminalTriggerScenario, wantStatus, wantRemove int64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), transporttest.HangLimit)
	defer cancel()
	for {
		status := scenario.statusCommands.Load()
		remove := scenario.removeCommands.Load()
		if status >= wantStatus && remove >= wantRemove {
			return
		}
		select {
		case <-scenario.commandObserved:
		case <-ctx.Done():
			t.Fatalf("maintenance commands did not start: status=%d/%d remove=%d/%d: %v", status, wantStatus, remove, wantRemove, ctx.Err())
		}
	}
}

func testPrivateMaintenanceRequestedScope(t *testing.T, request func(context.Context, string) error, wantIDs []int64) {
	t.Helper()
	fixture, client := newMaintenanceProbeFixture(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	rows := map[string]any{
		"0": queuefixture.StatusJob(0, protocol.InspectionGroupPrefix+"observed", queuefixture.Done("Success")),
		"1": queuefixture.StatusJob(1, protocol.InspectionGroupPrefix+"waiting", queuefixture.Done("Success")),
		"2": queuefixture.StatusJob(2, "delegate:ordinary", queuefixture.Done("Success")),
	}
	data := queuefixture.StatusPayload(t, rows, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	if err := os.WriteFile(filepath.Join(base, "test-status.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{0, 1} {
		if err := client.RegisterPrivateTerminalEvent(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	if err := RecordPrivateTerminalEvent(t.Context(), fixture.StateRoot, 0, "0"); err != nil {
		t.Fatal(err)
	}

	var authorizedIDs []int64
	authorizationCalls := 0
	client.options.SuccessfulCleanupAuthorizer = func(ctx context.Context, root string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		authorizationCalls++
		authorizedIDs = authorizedIDs[:0]
		for _, job := range jobs {
			authorizedIDs = append(authorizedIDs, job.ID)
		}
		return privateTerminalTriggerCleanupAuthorizer(ctx, root, binding, jobs)
	}
	var lock sync.Mutex
	var statusArguments [][]string
	client.options.Observer = func(event protocol.CommandEvent) {
		recordPrivateMaintenanceStatus(&lock, &statusArguments, event)
	}
	if err := request(t.Context(), fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	if !client.ScheduleRequestedPrivateQueueMaintenance(t.Context()) {
		t.Fatal("private maintenance was not scheduled")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	lock.Lock()
	observed := append([][]string(nil), statusArguments...)
	lock.Unlock()
	removedIDs := strings.Fields(string(fixturefiles.Read(t, filepath.Join(base, "test-kill-task-id"))))
	assertPrivateMaintenanceRequestedScope(t, observed, authorizedIDs, removedIDs, wantIDs, authorizationCalls)
}

func recordPrivateMaintenanceStatus(lock *sync.Mutex, statusArguments *[][]string, event protocol.CommandEvent) {
	if event.Stage != "entry" || !slices.Contains(event.Argv, "status") {
		return
	}
	lock.Lock()
	defer lock.Unlock()
	*statusArguments = append(*statusArguments, append([]string(nil), event.Argv...))
}

func assertPrivateMaintenanceRequestedScope(
	t *testing.T,
	statusArguments [][]string,
	authorizedIDs []int64,
	removedIDs []string,
	wantIDs []int64,
	authorizationCalls int,
) {
	t.Helper()
	if len(statusArguments) != 2 {
		t.Fatalf("status commands=%d, want authorization and revalidation", len(statusArguments))
	}
	for _, arguments := range statusArguments {
		if slices.Contains(arguments, "label%="+protocol.InspectionGroupPrefix) {
			t.Fatalf("event-backed maintenance used a label-filtered identity snapshot: %q", arguments)
		}
	}
	if authorizationCalls != 1 {
		t.Fatalf("cleanup authorization calls=%d, want 1", authorizationCalls)
	}
	slices.Sort(authorizedIDs)
	if !slices.Equal(authorizedIDs, wantIDs) {
		t.Fatalf("authorized maintenance candidates=%v, want %v", authorizedIDs, wantIDs)
	}
	wantRemoved := make([]string, 0, len(wantIDs))
	for _, id := range wantIDs {
		wantRemoved = append(wantRemoved, strconv.FormatInt(id, 10))
	}
	slices.Sort(removedIDs)
	if !slices.Equal(removedIDs, wantRemoved) {
		t.Fatalf("removed maintenance candidates=%v, want %v", removedIDs, wantRemoved)
	}
}
