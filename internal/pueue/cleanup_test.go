package pueue

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/maintenancewake"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/transporttest"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/terminalcallback"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestAuthorizedTerminalRemovalClearsCallbackAfterSuccessfulRemove(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	if err := client.RegisterPrivateTerminalEvent(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if err := RecordPrivateTerminalEvent(t.Context(), fixture.StateRoot, 0, "0"); err != nil {
		t.Fatal(err)
	}
	type observation struct {
		found bool
		err   error
	}
	observed := make(chan observation, 1)
	var once sync.Once
	client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage != "entry" || !strings.Contains(strings.Join(event.Argv, " "), "remove") {
			return
		}
		once.Do(func() {
			_, found, err := client.ReadPrivateTerminalEvent(t.Context(), 0)
			observed <- observation{found: found, err: err}
		})
	}
	snapshot := queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{{ID: 0, State: protocol.StateEnded}}}
	if err := client.removeAuthorizedTerminalRows(t.Context(), snapshot, []int64{0}); err != nil {
		t.Fatal(err)
	}
	result := <-observed
	if result.err != nil || !result.found {
		t.Fatalf("terminal callback state at remove entry: found=%t err=%v", result.found, result.err)
	}
	if _, found, err := client.ReadPrivateTerminalEvent(t.Context(), 0); err != nil || found {
		t.Fatalf("terminal callback state after successful remove: found=%t err=%v", found, err)
	}
}

func TestInspectionMaintenanceAuthorizesOnlyRowsWithTerminalEvents(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	rows := map[string]any{
		"0": queuefixture.StatusJob(0, protocol.InspectionGroupPrefix+"first", queuefixture.Done("Success")),
		"1": queuefixture.StatusJob(1, protocol.InspectionGroupPrefix+"second", queuefixture.Done("Success")),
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

	var authorized []queuestatus.Job
	client.options.SuccessfulCleanupAuthorizer = func(ctx context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		authorized = append([]queuestatus.Job(nil), jobs...)
		return privateTerminalTriggerCleanupAuthorizer(ctx, fixture.StateRoot, client.Binding(), jobs)
	}
	capture, err := client.capturePrivateCleanup(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := client.authorizePrivateCleanupCapture(t.Context(), capture)
	if err != nil {
		t.Fatal(err)
	}
	if len(capture.snapshot.Jobs) != 2 {
		t.Fatalf("cleanup snapshot jobs=%d, want 2 for identity revalidation", len(capture.snapshot.Jobs))
	}
	if len(authorized) != 1 || authorized[0].ID != 0 {
		t.Fatalf("authorized candidates=%+v, want only event-backed row 0", authorized)
	}
	if !slices.Equal(plan.RemoveIDs, []int64{0}) {
		t.Fatalf("authorized removals=%v, want [0]", plan.RemoveIDs)
	}
}

func TestFullMaintenanceIncludesOrdinaryAndEventlessInspectionRows(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	rows := map[string]any{
		"0": queuefixture.StatusJob(0, protocol.InspectionGroupPrefix+"observed", queuefixture.Done("Success")),
		"1": queuefixture.StatusJob(1, protocol.InspectionGroupPrefix+"delayed", queuefixture.Done("Success")),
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

	var authorized []queuestatus.Job
	client.options.SuccessfulCleanupAuthorizer = func(ctx context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		authorized = append([]queuestatus.Job(nil), jobs...)
		return privateTerminalTriggerCleanupAuthorizer(ctx, fixture.StateRoot, client.Binding(), jobs)
	}
	capture, err := client.capturePrivateCleanup(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := client.authorizePrivateCleanupCapture(t.Context(), capture)
	if err != nil {
		t.Fatal(err)
	}
	if len(capture.snapshot.Jobs) != 3 {
		t.Fatalf("cleanup snapshot jobs=%d, want 3 for identity revalidation", len(capture.snapshot.Jobs))
	}
	authorizedIDs := make([]int64, 0, len(authorized))
	for _, job := range authorized {
		authorizedIDs = append(authorizedIDs, job.ID)
	}
	slices.Sort(authorizedIDs)
	if !slices.Equal(authorizedIDs, []int64{0, 1, 2}) {
		t.Fatalf("authorized candidates=%v, want observed inspection 0, eventless inspection 1 and ordinary 2", authorizedIDs)
	}
	slices.Sort(plan.RemoveIDs)
	if !slices.Equal(plan.RemoveIDs, []int64{0, 1, 2}) {
		t.Fatalf("authorized removals=%v, want [0 1 2]", plan.RemoveIDs)
	}
}

func TestInspectionMaintenancePreservesDuplicateLabelEvidence(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	label := protocol.InspectionGroupPrefix + "duplicate"
	rows := map[string]any{
		"0": queuefixture.StatusJob(0, label, queuefixture.Done("Success")),
		"1": queuefixture.StatusJob(1, label, queuefixture.Done("Success")),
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

	var authorized []queuestatus.Job
	client.options.SuccessfulCleanupAuthorizer = func(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		authorized = append([]queuestatus.Job(nil), jobs...)
		return PrivateQueueCleanupPlan{}, nil
	}
	capture, err := client.capturePrivateCleanup(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.authorizePrivateCleanupCapture(t.Context(), capture); err != nil {
		t.Fatal(err)
	}
	if len(authorized) != 2 || authorized[0].Label == nil || authorized[1].Label == nil || *authorized[0].Label != label || *authorized[1].Label != label {
		t.Fatalf("duplicate-label evidence was hidden from authorization: %+v", authorized)
	}
}

func TestInspectionMaintenanceWithoutConfiguredCallbackUsesExactReconciliation(t *testing.T) {
	fixture := supervisorfixture.New(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	rootfixture.Directory(t, base)
	callbackLine := "  callback: " + strconv.Quote(terminalcallback.Legacy(base)) + "\n"
	config := strings.Replace(configfixture.ConfigYAML(base), callbackLine, "", 1)
	if config == configfixture.ConfigYAML(base) {
		t.Fatal("test did not remove the private callback")
	}
	if err := os.WriteFile(supervisorroot.ConfigPath(fixture.StateRoot), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if enabled, err := client.PrivateTerminalEventsEnabled(t.Context()); err != nil || enabled {
		t.Fatalf("terminal callback enabled=%t err=%v, want disabled", enabled, err)
	}
	rows := map[string]any{
		"0": queuefixture.StatusJob(0, protocol.InspectionGroupPrefix+"first", queuefixture.Done("Success")),
		"1": queuefixture.StatusJob(1, protocol.InspectionGroupPrefix+"second", queuefixture.Done("Success")),
	}
	data := queuefixture.StatusPayload(t, rows, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	if err := os.WriteFile(filepath.Join(base, "test-status.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	var authorized []queuestatus.Job
	client.options.SuccessfulCleanupAuthorizer = func(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		authorized = append([]queuestatus.Job(nil), jobs...)
		return PrivateQueueCleanupPlan{}, nil
	}
	capture, err := client.capturePrivateCleanup(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.authorizePrivateCleanupCapture(t.Context(), capture); err != nil {
		t.Fatal(err)
	}
	if len(authorized) != 2 {
		t.Fatalf("callback-disabled reconciliation candidates=%d, want 2", len(authorized))
	}
}

func TestAuthorizedTerminalRevalidationRejectsNewDuplicateLabel(t *testing.T) {
	label := protocol.InspectionGroupPrefix + "same"
	before := queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{{ID: 0, Label: &label, State: protocol.StateEnded, Group: "default", Succeeded: true}}}
	after := queuestatus.CloneQueueSnapshot(before)
	after.Jobs = append(after.Jobs, queuestatus.Job{ID: 1, Label: &label, State: protocol.StateEnded, Group: "default", Succeeded: true})
	if err := validateAuthorizedTerminalRows(before, after, []int64{0}); !errors.Is(err, ErrCleanupAuthorization) {
		t.Fatalf("new duplicate label revalidation error=%v, want cleanup authorization failure", err)
	}
}

func TestPrivateMaintenanceRejectsRowIdentityChangedAfterAuthorization(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	changedLabel := "delegate:changed:identity"
	client.options.SuccessfulCleanupAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		row := queuefixture.StatusJob(0, changedLabel, queuefixture.Done("Success"))
		data := queuefixture.StatusPayload(t, map[string]any{"0": row}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
		if err := os.WriteFile(filepath.Join(base, "test-status.json"), data, 0o600); err != nil {
			return PrivateQueueCleanupPlan{}, err
		}
		return PrivateQueueCleanupPlan{RemoveIDs: []int64{0}}, nil
	}
	logOutput := captureMaintenanceProbeLog(t)
	if !client.MaintainPrivateQueue(t.Context()) {
		t.Fatal("private maintenance was unavailable")
	}
	if _, err := os.Lstat(filepath.Join(base, "test-kill-task-id")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("changed numeric ID was removed: %v", err)
	}
	if output := logOutput(); !strings.Contains(output, ErrCleanupAuthorization.Error()) {
		t.Fatalf("changed identity cleanup log=%q, want authorization failure", output)
	}
}

func TestScheduledPrivateMaintenanceDefersIncompleteGeneration(t *testing.T) {
	fixture, client := newMaintenanceProbeFixture(t)
	client.options.SuccessfulCleanupAuthorizer = privateTerminalTriggerCleanupAuthorizer
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	if !isPrivateClient(client) {
		t.Fatal("maintenance fixture did not create a private client")
	}
	if err := markPrivateBootstrapPending(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	if !isPrivateClient(client) {
		t.Fatal("bootstrap journal changed private client identity")
	}
	logOutput := captureMaintenanceProbeLog(t)
	if _, err := requestPrivateQueueMaintenance(t.Context(), fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	if !client.ScheduleRequestedPrivateQueueMaintenance(t.Context()) {
		t.Fatal("private maintenance was not scheduled")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(base, "test-kill-task-id")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("incomplete generation was mutated: %v", err)
	}
	record, err := maintenancewake.Read(base)
	if err != nil {
		t.Fatal(err)
	}
	if record.Requested != 1 || record.Attempted != 0 || record.Completed != 0 {
		t.Fatalf("incomplete generation consumed maintenance request: %+v", record)
	}
	if output := logOutput(); !strings.Contains(output, protocol.ErrPrivateSupervisorMigrationRequired.Error()) {
		t.Fatalf("incomplete generation cleanup log=%q, want migration deferral", output)
	}
}

func TestPrivateQueueMaintenanceTimeoutIsIndependentFromInspectionTimeout(t *testing.T) {
	wantDefault := time.Duration(privateQueueMaintenanceObservationPhases) * DefaultObservationTimeout
	if got := privateQueueMaintenanceTimeout(5 * time.Minute); got != wantDefault {
		t.Fatalf("maintenance timeout=%s, want phased cap %s", got, wantDefault)
	}
	wantShort := time.Duration(privateQueueMaintenanceObservationPhases) * 250 * time.Millisecond
	if got := privateQueueMaintenanceTimeout(250 * time.Millisecond); got != wantShort {
		t.Fatalf("short maintenance timeout=%s, want phased timeout %s", got, wantShort)
	}
}

func startRequestedPrivateMaintenanceContenders(
	ctx context.Context,
	client *Client,
	stateRoot string,
	contenderCount int,
) requestedPrivateMaintenanceBatch {
	start := make(chan struct{})
	run := make(chan struct{})
	results := make(chan requestedPrivateMaintenanceResult, contenderCount)
	var requests sync.WaitGroup
	var contenders sync.WaitGroup
	requests.Add(contenderCount)
	contenders.Add(contenderCount)
	for range contenderCount {
		go func() {
			defer contenders.Done()
			<-start
			generation, requestErr := requestPrivateQueueMaintenance(ctx, stateRoot)
			requests.Done()
			<-run
			started := requestErr == nil && client.RunRequestedPrivateQueueMaintenance(ctx)
			results <- requestedPrivateMaintenanceResult{
				generation: generation,
				started:    started,
				err:        requestErr,
			}
		}()
	}
	requestsDone := make(chan struct{})
	go func() {
		requests.Wait()
		close(requestsDone)
	}()
	contendersDone := make(chan struct{})
	go func() {
		contenders.Wait()
		close(results)
		close(contendersDone)
	}()
	close(start)
	return requestedPrivateMaintenanceBatch{
		results:        results,
		requestsDone:   requestsDone,
		contendersDone: contendersDone,
		release:        sync.OnceFunc(func() { close(run) }),
	}
}

func waitForRequestedPrivateMaintenanceRequests(
	t *testing.T,
	scenario *privateTerminalTriggerScenario,
	requestsDone <-chan struct{},
	ownerDone <-chan bool,
) {
	t.Helper()
	waitContext, cancelWait := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancelWait()
	select {
	case <-requestsDone:
	case ownerStarted := <-ownerDone:
		scenario.releaseStatus(t)
		t.Fatalf("elected maintenance owner returned before status release: started=%t", ownerStarted)
	case <-waitContext.Done():
		scenario.releaseStatus(t)
		t.Fatalf("durable maintenance requests did not finish: %v", waitContext.Err())
	}
}

func waitForRequestedPrivateMaintenanceContenders(
	t *testing.T,
	scenario *privateTerminalTriggerScenario,
	contendersDone <-chan struct{},
	ownerDone <-chan bool,
) {
	t.Helper()
	waitContext, cancelWait := context.WithTimeout(t.Context(), transporttest.HangLimit)
	defer cancelWait()
	select {
	case <-contendersDone:
	case ownerStarted := <-ownerDone:
		scenario.releaseStatus(t)
		t.Fatalf("elected maintenance owner returned before status release: started=%t", ownerStarted)
	case <-waitContext.Done():
		scenario.releaseStatus(t)
		t.Fatalf("maintenance contenders waited behind the elected owner: %v", waitContext.Err())
	}
}

func assertRequestedPrivateMaintenanceContenders(
	t *testing.T,
	results <-chan requestedPrivateMaintenanceResult,
	firstGeneration, lastGeneration uint64,
) {
	t.Helper()
	seen := make(map[uint64]struct{}, int(lastGeneration-firstGeneration+1))
	for result := range results {
		if result.err != nil {
			t.Fatalf("publish maintenance generation: %v", result.err)
		}
		if !result.started {
			t.Fatalf("maintenance generation %d was not admitted", result.generation)
		}
		if result.generation < firstGeneration || result.generation > lastGeneration {
			t.Fatalf("maintenance generation=%d, want range [%d,%d]", result.generation, firstGeneration, lastGeneration)
		}
		if _, duplicate := seen[result.generation]; duplicate {
			t.Fatalf("maintenance generation %d was published more than once", result.generation)
		}
		seen[result.generation] = struct{}{}
	}
	want := int(lastGeneration - firstGeneration + 1)
	if len(seen) != want {
		t.Fatalf("published maintenance generations=%d, want %d", len(seen), want)
	}
}

func waitForRequestedPrivateMaintenanceOwner(t *testing.T, ownerDone <-chan bool) {
	t.Helper()
	waitContext, cancelWait := context.WithTimeout(t.Context(), transporttest.HangLimit)
	defer cancelWait()
	select {
	case started := <-ownerDone:
		if !started {
			t.Fatal("elected maintenance owner was not admitted")
		}
	case <-waitContext.Done():
		t.Fatalf("elected maintenance owner did not finish after release: %v", waitContext.Err())
	}
}

func testPrivateTerminalTriggerCoalescing(t *testing.T, operation string, trigger func(*Client), wantStatus, wantRemove int64) {
	t.Helper()
	scenario := newPrivateTerminalTriggerScenario(t, operation, wantRemove != 0)
	runPrivateTerminalTriggerScenario(t, scenario, operation, trigger)
	if got := scenario.statusCommands.Load(); got != wantStatus {
		t.Fatalf("concurrent %s issued %d queue snapshots, want %d", operation, got, wantStatus)
	}
	if got := scenario.removeCommands.Load(); got != wantRemove {
		t.Fatalf("concurrent %s issued %d removals, want %d", operation, got, wantRemove)
	}
	if wantRemove != 0 {
		assertPrivateTerminalTriggerRemoved(t, scenario)
	}
}

func newPrivateTerminalTriggerScenario(t *testing.T, operation string, recordKill bool) *privateTerminalTriggerScenario {
	t.Helper()
	fixture, client := supervisorLeaseTestBind(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	writeLargePrivateQueue(t, fixture.StateRoot, true)
	if recordKill {
		if err := os.WriteFile(filepath.Join(base, "test-record-kill"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	scenario := &privateTerminalTriggerScenario{
		fixture:         fixture,
		client:          client,
		base:            base,
		startedPath:     filepath.Join(base, operation+"-status-started"),
		releasePath:     filepath.Join(base, operation+"-status-release"),
		commandObserved: make(chan struct{}, 1),
	}
	client.options.SuccessfulCleanupAuthorizer = privateTerminalTriggerCleanupAuthorizer
	client.options.Environment = append(os.Environ(), "PRIVATE_STATUS_STARTED="+scenario.startedPath, "PRIVATE_STATUS_RELEASE="+scenario.releasePath)
	client.options.Observer = scenario.observeCommand
	t.Cleanup(func() { scenario.releaseStatus(t) })
	return scenario
}

func privateTerminalTriggerCleanupAuthorizer(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
	plan := PrivateQueueCleanupPlan{RemoveIDs: make([]int64, 0, len(jobs))}
	for _, job := range jobs {
		if job.State == protocol.StateEnded {
			plan.RemoveIDs = append(plan.RemoveIDs, job.ID)
		}
	}
	return plan, nil
}

func (scenario *privateTerminalTriggerScenario) observeCommand(event protocol.CommandEvent) {
	if event.Stage != "entry" {
		return
	}
	for _, argument := range event.Argv {
		switch argument {
		case "status":
			scenario.statusCommands.Add(1)
		case "remove":
			scenario.removeCommands.Add(1)
		}
	}
	select {
	case scenario.commandObserved <- struct{}{}:
	default:
	}
}

func (scenario *privateTerminalTriggerScenario) releaseStatus(t *testing.T) {
	scenario.releaseOnce.Do(func() {
		if err := os.WriteFile(scenario.releasePath, nil, 0o600); err != nil {
			t.Error(err)
		}
	})
}

func runPrivateTerminalTriggerScenario(t *testing.T, scenario *privateTerminalTriggerScenario, operation string, trigger func(*Client)) {
	t.Helper()
	leaderDone := make(chan struct{})
	go func() {
		trigger(scenario.client)
		close(leaderDone)
	}()
	waitForPrivateFixtureMarker(t, scenario.startedPath)

	callersReady, callersDone := startPrivateTerminalTriggerCallers(scenario.client, trigger)
	<-callersReady
	waitForPrivateTerminalTriggerCallers(t, scenario, operation, callersDone, leaderDone)
	scenario.releaseStatus(t)
	waitForPrivateTerminalTriggerLeader(t, operation, leaderDone)
}

func startPrivateTerminalTriggerCallers(client *Client, trigger func(*Client)) (<-chan struct{}, <-chan struct{}) {
	var callers sync.WaitGroup
	var ready sync.WaitGroup
	ready.Add(200)
	for range 200 {
		callers.Add(1)
		go func() {
			defer callers.Done()
			ready.Done()
			trigger(client)
		}()
	}
	callersReady := make(chan struct{})
	go func() {
		ready.Wait()
		close(callersReady)
	}()
	callersDone := make(chan struct{})
	go func() {
		callers.Wait()
		close(callersDone)
	}()
	return callersReady, callersDone
}

func waitForPrivateTerminalTriggerCallers(t *testing.T, scenario *privateTerminalTriggerScenario, operation string, callersDone, leaderDone <-chan struct{}) {
	callerContext, cancelCallers := context.WithTimeout(t.Context(), transporttest.HangLimit)
	defer cancelCallers()
	select {
	case <-callersDone:
	case <-callerContext.Done():
		scenario.releaseStatus(t)
		<-leaderDone
		t.Fatalf("%s callers waited behind the elected trigger: %v", operation, callerContext.Err())
	}
}

func waitForPrivateTerminalTriggerLeader(t *testing.T, operation string, leaderDone <-chan struct{}) {
	leaderContext, cancelLeader := context.WithTimeout(t.Context(), transporttest.HangLimit)
	defer cancelLeader()
	select {
	case <-leaderDone:
	case <-leaderContext.Done():
		t.Fatalf("elected %s did not complete: %v", operation, leaderContext.Err())
	}
}

func assertPrivateTerminalTriggerRemoved(t *testing.T, scenario *privateTerminalTriggerScenario) {
	removed := strings.Fields(string(fixturefiles.Read(t, filepath.Join(scenario.base, "test-kill-task-id"))))
	want := make([]string, 199)
	for id := range want {
		want[id] = strconv.Itoa(id)
	}
	slices.Sort(removed)
	slices.Sort(want)
	if !slices.Equal(removed, want) {
		t.Fatalf("maintenance removed rows=%v, want terminal IDs 0..198 exactly once", removed)
	}
}

func testPrivateMaintenanceProbe(t *testing.T, acquire func(context.Context, string, func() error) error) {
	t.Helper()
	fixture, client := newMaintenanceProbeFixture(t)
	base := filepath.Dir(client.Binding().ConfigPath)
	logOutput := captureMaintenanceProbeLog(t)
	var commands atomic.Int64
	client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "entry" {
			commands.Add(1)
		}
	}
	authorizations := 0
	client.options.SuccessfulCleanupAuthorizer = func(ctx context.Context, root string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		authorizations++
		assertMaintenanceProbeAuthorization(t, fixture.StateRoot, client.Binding(), ctx.Err(), root, binding, jobs)
		return PrivateQueueCleanupPlan{RemoveIDs: []int64{0}}, nil
	}
	lease := supervisorLeaseTestHold(t, fixture.StateRoot, acquire)

	// Callback entry in the holder proves contention before the fault call.
	// Returning before this deadline distinguishes skipping from waiting for
	// maintenance's observation timeout and suppressing that error.
	faultContext, cancelFault := context.WithTimeout(t.Context(), 250*time.Millisecond)
	client.MaintainPrivateQueue(faultContext)
	faultErr := faultContext.Err()
	cancelFault()
	if faultErr != nil {
		t.Fatalf("opportunistic maintenance waited for a busy lock: %v", faultErr)
	}
	if authorizations != 0 || commands.Load() != 0 {
		t.Fatalf("busy maintenance entered cleanup: authorizations=%d commands=%d", authorizations, commands.Load())
	}
	fixturefiles.AssertMissing(t, filepath.Join(base, "test-kill-task-id"))
	if output := logOutput(); output != "" {
		t.Fatalf("busy maintenance logged an error instead of silently skipping: %s", output)
	}
	// Required transitions still wait even though optional cleanup skips.
	supervisorLeaseTestBlocked(t, fixture.StateRoot, WithBootstrapLock)
	lease.finish(t)

	startPrivateMaintenancePass(t, client, func() {}).requireCompleted(t)
	if authorizations != 1 || commands.Load() != 3 {
		t.Fatalf("available maintenance did not observe, authorize, and remove once: authorizations=%d commands=%d", authorizations, commands.Load())
	}
	if removed := string(fixturefiles.Read(t, filepath.Join(base, "test-kill-task-id"))); removed != "0\n" {
		t.Fatalf("maintenance removed unexpected numeric targets: %q", removed)
	}
	if output := logOutput(); output != "" {
		t.Fatalf("successful maintenance logged an error: %s", output)
	}
}

func newMaintenanceProbeFixture(t *testing.T) (supervisorfixture.Paths, *Client) {
	t.Helper()
	fixture, client := supervisorLeaseTestBind(t)
	seedMaintenanceProbeFixture(t, client)
	return fixture, client
}

func newMaintenanceProbeFixtureAtBase(t *testing.T, owner *privateStatusFixture) (supervisorfixture.Paths, *Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	fixture, client := owner.bind(t, ctx, Options{ObservationTimeout: 10 * time.Second})
	seedMaintenanceProbeFixture(t, client)
	return fixture, client
}

func seedMaintenanceProbeFixture(t *testing.T, client *Client) {
	t.Helper()
	base := filepath.Dir(client.Binding().ConfigPath)
	row := queuefixture.StatusJob(0, "finished", queuefixture.Done("Success"))
	data := queuefixture.StatusPayload(t, map[string]any{"0": row}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	if err := os.WriteFile(filepath.Join(base, "test-status.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "test-record-kill"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertMaintenanceProbeAuthorization(t *testing.T, wantRoot string, wantBinding supervisorref.SupervisorRef, ctxErr error, root string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) {
	t.Helper()
	if ctxErr != nil || root != wantRoot || binding != wantBinding {
		t.Errorf("cleanup authorization lost its context or supervisor binding: root=%q binding=%+v err=%v", root, binding, ctxErr)
	}
	if len(jobs) != 1 || jobs[0].ID != 0 || jobs[0].State != protocol.StateEnded || !jobs[0].Succeeded {
		t.Errorf("cleanup authorization did not receive the exact terminal snapshot: %+v", jobs)
	}
}

func captureMaintenanceProbeLog(t *testing.T) func() string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "maintenance-log-")
	if err != nil {
		t.Fatal(err)
	}
	previous := log.Writer()
	log.SetOutput(file)
	t.Cleanup(func() {
		log.SetOutput(previous)
		if closeErr := file.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return func() string {
		return string(fixturefiles.Read(t, file.Name()))
	}
}
