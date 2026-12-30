package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandline"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/workerlaunch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type failFirstEnqueueObserver struct {
	fake           *fakeSupervisor
	hidden         string
	moved          bool
	failNext       bool
	observerErr    error
	enqueueEntries int
}

type enqueueStatusTransition struct {
	fake     *fakeSupervisor
	status   []byte
	entered  chan struct{}
	once     sync.Once
	entries  atomic.Int32
	writeErr error
}

func prepareStagedOrdinarySubmission(t *testing.T, fake *fakeSupervisor) (*taskFixture, *taskdir.SubmissionReservation, protocol.Identity, protocol.Launch) {
	t.Helper()
	fixture := newTaskFixture(t, fake.client.Binding())
	permit, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		releaseStagedSubmissionPermit(t, permit)
	})
	record, err := permit.Record()
	if err != nil {
		t.Fatal(err)
	}
	return fixture, permit, identityFromRecord(record), protocol.Launch{
		RunnerExecutable: fake.executable,
		RootPath:         fixture.store.Root,
		Supervised:       true,
	}
}

// requireNoStagedSubmissionMarker requires the task to carry no submission
// marker: no add can have started, so it stays free to submit again.
func requireNoStagedSubmissionMarker(t *testing.T, td *taskdir.TaskDir, when string) {
	t.Helper()
	if _, err := td.ReadSubmission(); !task.RecordAbsent(err) {
		t.Fatalf("submission marker %s = %v, want absent", when, err)
	}
}

func releaseStagedSubmissionPermit(t *testing.T, permit *taskdir.SubmissionReservation) {
	t.Helper()
	releaseErr := permit.Release()
	if releaseErr != nil {
		t.Error(releaseErr)
	}
}

func appendStagedEnvironment(fake *fakeSupervisor, values ...string) {
	fake.client.options.Environment = append(append([]string(nil), fake.client.options.Environment...), values...)
}

func stagedInvocations(t *testing.T, fake *fakeSupervisor, command string) [][]string {
	t.Helper()
	var result [][]string
	for _, invocation := range commandlog.Read(t, fake.logPath) {
		if len(invocation) <= 2 || invocation[2] != command {
			continue
		}
		if len(invocation) > 3 && invocation[3] == "--help" {
			continue
		}
		result = append(result, invocation)
	}
	return result
}

func stagedHelpInvocations(t *testing.T, fake *fakeSupervisor, command string) [][]string {
	t.Helper()
	var result [][]string
	for _, invocation := range commandlog.Read(t, fake.logPath) {
		if len(invocation) > 3 && invocation[2] == command && invocation[3] == "--help" {
			result = append(result, invocation)
		}
	}
	return result
}

func stagedStateForTest(t *testing.T, state protocol.State) map[string]any {
	t.Helper()
	switch state {
	case protocol.StateStashed:
		return map[string]any{"Stashed": map[string]any{"enqueue_at": nil, "future_stashed_field": true}}
	case protocol.StateQueued:
		return map[string]any{"Queued": map[string]any{"enqueued_at": queuefixture.StatusTime}}
	case protocol.StateRunning:
		return map[string]any{"Running": map[string]any{"enqueued_at": queuefixture.StatusTime, "start": queuefixture.StatusTime}}
	case protocol.StateEnded:
		return map[string]any{"Done": map[string]any{"enqueued_at": queuefixture.StatusTime, "start": queuefixture.StatusTime, "end": queuefixture.StatusTime, "result": "Success"}}
	case protocol.StateUnknown:
		return map[string]any{"Locked": map[string]any{"previous_status": map[string]any{"Queued": map[string]any{"enqueued_at": queuefixture.StatusTime}}}}
	default:
		t.Fatalf("unsupported staged test state %q", state)
		return nil
	}
}

func stagedRecoveryStateForTest(t *testing.T, state protocol.State, scheduled bool) map[string]any {
	t.Helper()
	if scheduled {
		return map[string]any{"Stashed": map[string]any{"enqueue_at": queuefixture.StatusTime}}
	}
	return stagedStateForTest(t, state)
}

func writeStagedOrdinaryStatus(t *testing.T, fake *fakeSupervisor, identity protocol.Identity, id int64, state protocol.State, label, group string) {
	t.Helper()
	writeStagedOrdinaryStatusState(t, fake, identity, id, stagedStateForTest(t, state), label, group)
}

func writeStagedOrdinaryStatusState(t *testing.T, fake *fakeSupervisor, identity protocol.Identity, id int64, state map[string]any, label, group string) {
	t.Helper()
	if label == "" {
		label = identity.Label()
	}
	job := queuefixture.StatusJob(id, label, state)
	job["group"] = group
	data := queuefixture.StatusPayload(t, map[string]any{strconv.FormatInt(id, 10): job}, map[string]any{
		group: map[string]any{"status": "Running", "parallel_tasks": 0},
	})
	if err := os.WriteFile(fake.statusPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeStagedInspectionStatus(t *testing.T, fake *fakeSupervisor, identity protocol.InspectionIdentity, id int64, state protocol.State, label, group string) {
	t.Helper()
	writeStagedInspectionStatusState(t, fake, identity, id, stagedStateForTest(t, state), label, group)
}

func writeStagedInspectionStatusWithLaunch(t *testing.T, fake *fakeSupervisor, identity protocol.InspectionIdentity, id int64, state protocol.State, launch protocol.Launch) {
	t.Helper()
	writeStagedInspectionStatusStateWithCommand(t, fake, identity, id, stagedStateForTest(t, state), "", identity.Group(), commandline.Command(workerlaunch.Inspection(launch, identity)...))
}

func writeStagedInspectionStatusState(t *testing.T, fake *fakeSupervisor, identity protocol.InspectionIdentity, id int64, state map[string]any, label, group string) {
	t.Helper()
	writeStagedInspectionStatusStateWithCommand(t, fake, identity, id, state, label, group, "")
}

func writeStagedInspectionStatusStateWithCommand(t *testing.T, fake *fakeSupervisor, identity protocol.InspectionIdentity, id int64, state map[string]any, label, group, command string) {
	t.Helper()
	if label == "" {
		label = identity.Label()
	}
	if group == "" {
		group = identity.Group()
	}
	job := queuefixture.StatusJob(id, label, state)
	job["group"] = group
	if command != "" {
		job["original_command"] = command
		job["command"] = command
	}
	parallel := 1
	if identity.Group() == "default" {
		parallel = 0
	}
	data := queuefixture.StatusPayload(t, map[string]any{strconv.FormatInt(id, 10): job}, map[string]any{
		identity.Group(): map[string]any{"status": "Running", "parallel_tasks": parallel},
	})
	if err := os.WriteFile(fake.statusPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertExactOrdinaryStagedObservation(t *testing.T, candidate queueobservation.Observation, identity protocol.Identity) {
	t.Helper()
	if candidate.State != protocol.StateStashed || !candidate.Matched || candidate.Group != "default" || candidate.Identity.Label() != identity.Label() {
		t.Fatalf("commit did not receive the exact Stashed receipt: %+v", candidate)
	}
}

func captureOrdinaryStagedCommit(t *testing.T, fake *fakeSupervisor, identity protocol.Identity, committed *queueobservation.Observation) SubmissionCommit {
	t.Helper()
	return func(candidate queueobservation.Observation) error {
		*committed = candidate
		assertExactOrdinaryStagedObservation(t, candidate, identity)
		if enqueueCount := len(stagedInvocations(t, fake, "enqueue")); enqueueCount != 0 {
			t.Fatalf("enqueue ran before commit: %d invocations", enqueueCount)
		}
		return nil
	}
}

func assertInitialOrdinaryStagedCommands(t *testing.T, fake *fakeSupervisor) {
	t.Helper()
	adds := stagedInvocations(t, fake, "add")
	if len(adds) != 1 || !slices.Contains(adds[0], "--stashed") || slices.Contains(adds[0], "--immediate") {
		t.Fatalf("staged add command was not issued exactly once: %+v", adds)
	}
	enqueues := stagedInvocations(t, fake, "enqueue")
	if len(enqueues) != 1 || !slices.Equal(enqueues[0], []string{"-c", fake.configPath, "enqueue", "7"}) {
		t.Fatalf("wrong exact enqueue command: %+v", enqueues)
	}
}

func installFailFirstEnqueueObserver(t *testing.T, fake *fakeSupervisor) *failFirstEnqueueObserver {
	t.Helper()
	observer := &failFirstEnqueueObserver{fake: fake, hidden: fake.executable + ".enqueue-hidden", failNext: true}
	fake.client.options.Observer = observer.observe
	t.Cleanup(func() {
		observer.restore(t)
	})
	return observer
}

// effectiveEnqueueCommand reports whether argv schedules a staged row rather
// than probing the enqueue help surface. Callers choose the event stage.
func effectiveEnqueueCommand(argv []string) bool {
	return slices.Contains(argv, "enqueue") && !slices.Contains(argv, "--help")
}

func (o *failFirstEnqueueObserver) observe(event protocol.CommandEvent) {
	if !effectiveEnqueueCommand(event.Argv) {
		return
	}
	switch event.Stage {
	case "entry":
		o.enqueueEntries++
		if o.failNext {
			o.failNext = false
			o.observerErr = os.Rename(o.fake.executable, o.hidden)
			o.moved = o.observerErr == nil
		}
	case "completed":
		if event.PID == 0 && o.moved {
			restoreErr := os.Rename(o.hidden, o.fake.executable)
			o.observerErr = errors.Join(o.observerErr, restoreErr)
			o.moved = restoreErr != nil
		}
	}
}

func (o *failFirstEnqueueObserver) restore(t *testing.T) {
	t.Helper()
	if !o.moved {
		return
	}
	restoreErr := os.Rename(o.hidden, o.fake.executable)
	if restoreErr != nil {
		t.Error(restoreErr)
		return
	}
	o.moved = false
}

func installEnqueueStatusTransition(fake *fakeSupervisor, status []byte) *enqueueStatusTransition {
	transition := &enqueueStatusTransition{fake: fake, status: status, entered: make(chan struct{})}
	fake.client.options.Observer = transition.observe
	return transition
}

func (t *enqueueStatusTransition) observe(event protocol.CommandEvent) {
	if event.Stage != "entry" || !effectiveEnqueueCommand(event.Argv) {
		return
	}
	t.entries.Add(1)
	t.once.Do(func() {
		t.writeErr = os.WriteFile(t.fake.statusPath, t.status, 0o600)
		close(t.entered)
	})
}

func ordinaryQueuedStatus(t *testing.T, identity protocol.Identity, id int64) []byte {
	t.Helper()
	job := queuefixture.StatusJob(id, identity.Label(), stagedStateForTest(t, protocol.StateQueued))
	job["group"] = "default"
	return queuefixture.StatusPayload(t, map[string]any{strconv.FormatInt(id, 10): job}, map[string]any{
		"default": map[string]any{"status": "Running", "parallel_tasks": 0},
	})
}

func inspectionQueuedStatus(t *testing.T, identity protocol.InspectionIdentity, id int64) []byte {
	t.Helper()
	job := queuefixture.StatusJob(id, identity.Label(), stagedStateForTest(t, protocol.StateQueued))
	job["group"] = identity.Group()
	return queuefixture.StatusPayload(t, map[string]any{strconv.FormatInt(id, 10): job}, map[string]any{
		identity.Group(): map[string]any{"status": "Running", "parallel_tasks": 1},
	})
}

func inspectionQueuedStatusWithLaunch(t *testing.T, identity protocol.InspectionIdentity, id int64, launch protocol.Launch) []byte {
	t.Helper()
	job := queuefixture.StatusJob(id, identity.Label(), stagedStateForTest(t, protocol.StateQueued))
	job["group"] = identity.Group()
	command := commandline.Command(workerlaunch.Inspection(launch, identity)...)
	job["original_command"] = command
	job["command"] = command
	parallel := uint64(1)
	if identity.Group() == "default" {
		parallel = 0
	}
	return queuefixture.StatusPayload(t, map[string]any{strconv.FormatInt(id, 10): job}, map[string]any{
		identity.Group(): map[string]any{"status": "Running", "parallel_tasks": parallel},
	})
}

func (r ordinaryRecoveryResult) pendingCommand() *Pending { return r.observation.Pending }

func (r inspectionRecoveryResult) pendingCommand() *Pending { return r.observation.Pending }

func startOrdinaryRecovery(scope *testCallScope, client *Client, identity protocol.Identity, id int64) *testCall[ordinaryRecoveryResult] {
	ctx := scope.context()
	return startTestCall(scope, func() ordinaryRecoveryResult {
		observation, recoveryErr := client.RecoverStagedWithGate(ctx, identity, id, noApplicationGate(), func(candidate queueobservation.Observation) error {
			if candidate.State != protocol.StateStashed {
				return errors.New("first recovery did not commit Stashed state")
			}
			return nil
		})
		return ordinaryRecoveryResult{observation: observation, err: recoveryErr}
	})
}

func startInspectionRecovery(scope *testCallScope, client *Client, identity protocol.InspectionIdentity, id int64) *testCall[inspectionRecoveryResult] {
	ctx := scope.context()
	return startTestCall(scope, func() inspectionRecoveryResult {
		observation, recoveryErr := client.RecoverInspectionStagedWithGate(ctx, identity, id, noApplicationGate(), func(candidate queueobservation.InspectionObservation) error {
			if candidate.Job.State != protocol.StateStashed {
				return errors.New("first inspection recovery did not commit Stashed state")
			}
			return nil
		})
		return inspectionRecoveryResult{observation: observation, err: recoveryErr}
	})
}

func runOrdinaryStagedRecoveryCase(t *testing.T, testCase ordinaryStagedRecoveryCase) {
	t.Helper()
	fake := newFakeSupervisor(t, "ok")
	_, _, identity, _ := prepareStagedOrdinarySubmission(t, fake)
	state := stagedRecoveryStateForTest(t, testCase.state, testCase.scheduled)
	writeStagedOrdinaryStatusState(t, fake, identity, testCase.rowID, state, testCase.label, "default")
	commits := 0
	observation, recoveryErr := fake.client.RecoverStagedWithGate(context.Background(), identity, 7, noApplicationGate(), func(candidate queueobservation.Observation) error {
		commits++
		if candidate.State != protocol.StateStashed || candidate.NumericTaskID != 7 {
			t.Fatalf("recovery callback received the wrong row: %+v", candidate)
		}
		return nil
	})
	enqueueCount := len(stagedInvocations(t, fake, "enqueue"))
	assertOrdinaryStagedRecovery(t, testCase.expectation, observation, recoveryErr, commits, enqueueCount)
}

func assertOrdinaryStagedRecovery(t *testing.T, expectation stagedRecoveryExpectation, observation queueobservation.Observation, recoveryErr error, commits, enqueueCount int) {
	t.Helper()
	switch expectation {
	case expectStashedRecovery:
		assertSuccessfulOrdinaryStashedRecovery(t, observation, recoveryErr, commits, enqueueCount)
	case expectQueuedRejection:
		assertRejectedOrdinaryQueuedRecovery(t, observation, recoveryErr, commits, enqueueCount)
	case expectRejectedRecovery:
		assertRejectedOrdinaryRecovery(t, observation, recoveryErr, commits, enqueueCount)
	default:
		t.Fatalf("unknown ordinary recovery expectation %d", expectation)
	}
}

func assertSuccessfulOrdinaryStashedRecovery(t *testing.T, observation queueobservation.Observation, recoveryErr error, commits, enqueueCount int) {
	t.Helper()
	if recoveryErr != nil || commits != 1 || !observation.Matched || observation.State != protocol.StateStashed || enqueueCount != 1 {
		t.Fatalf("exact Stashed recovery failed: observation=%+v err=%v commits=%d enqueues=%d", observation, recoveryErr, commits, enqueueCount)
	}
}

func assertRejectedOrdinaryQueuedRecovery(t *testing.T, observation queueobservation.Observation, recoveryErr error, commits, enqueueCount int) {
	t.Helper()
	if !errors.Is(recoveryErr, protocol.ErrUnknown) || commits != 0 || !observation.Matched || observation.State != protocol.StateQueued || enqueueCount != 0 {
		t.Fatalf("already-queued recovery was not rejected: observation=%+v err=%v commits=%d enqueues=%d", observation, recoveryErr, commits, enqueueCount)
	}
}

func assertRejectedOrdinaryRecovery(t *testing.T, observation queueobservation.Observation, recoveryErr error, commits, enqueueCount int) {
	t.Helper()
	if !errors.Is(recoveryErr, protocol.ErrUnknown) || commits != 0 || enqueueCount != 0 {
		t.Fatalf("unsafe recovery was accepted: observation=%+v err=%v commits=%d enqueues=%d", observation, recoveryErr, commits, enqueueCount)
	}
}

func runInspectionStagedRecoveryCase(t *testing.T, testCase inspectionStagedRecoveryCase) {
	t.Helper()
	fake := newInspectionSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	identity := protocol.InspectionIdentity{RootID: fixture.store.RootID, TaskID: fixture.taskDir.TaskID}
	group := testCase.group
	if group == "" {
		group = identity.Group()
	}
	state := stagedRecoveryStateForTest(t, testCase.state, testCase.scheduled)
	writeStagedInspectionStatusState(t, fake, identity, testCase.rowID, state, testCase.label, group)
	commits := 0
	observation, recoveryErr := fake.client.RecoverInspectionStagedWithGate(context.Background(), identity, 9, noApplicationGate(), func(candidate queueobservation.InspectionObservation) error {
		commits++
		if candidate.Job.State != protocol.StateStashed || candidate.Job.ID != 9 {
			t.Fatalf("inspection recovery callback received the wrong row: %+v", candidate)
		}
		return nil
	})
	enqueueCount := len(stagedInvocations(t, fake, "enqueue"))
	assertInspectionStagedRecovery(t, testCase.expectation, observation, recoveryErr, commits, enqueueCount)
}

func assertInspectionStagedRecovery(t *testing.T, expectation stagedRecoveryExpectation, observation queueobservation.InspectionObservation, recoveryErr error, commits, enqueueCount int) {
	t.Helper()
	switch expectation {
	case expectStashedRecovery:
		assertSuccessfulInspectionStashedRecovery(t, observation, recoveryErr, commits, enqueueCount)
	case expectQueuedRejection:
		assertRejectedInspectionQueuedRecovery(t, observation, recoveryErr, commits, enqueueCount)
	case expectRejectedRecovery:
		assertRejectedInspectionRecovery(t, observation, recoveryErr, commits, enqueueCount)
	default:
		t.Fatalf("unknown inspection recovery expectation %d", expectation)
	}
}

func assertSuccessfulInspectionStashedRecovery(t *testing.T, observation queueobservation.InspectionObservation, recoveryErr error, commits, enqueueCount int) {
	t.Helper()
	if recoveryErr != nil || commits != 1 || !observation.Matched || observation.Job.State != protocol.StateStashed || enqueueCount != 1 {
		t.Fatalf("exact Stashed inspection recovery failed: observation=%+v err=%v commits=%d enqueues=%d", observation, recoveryErr, commits, enqueueCount)
	}
}

func assertRejectedInspectionQueuedRecovery(t *testing.T, observation queueobservation.InspectionObservation, recoveryErr error, commits, enqueueCount int) {
	t.Helper()
	if !errors.Is(recoveryErr, protocol.ErrUnknown) || commits != 0 || !observation.Matched || observation.Job.State != protocol.StateQueued || enqueueCount != 0 {
		t.Fatalf("already-queued inspection recovery was not rejected: observation=%+v err=%v commits=%d enqueues=%d", observation, recoveryErr, commits, enqueueCount)
	}
}

func assertRejectedInspectionRecovery(t *testing.T, observation queueobservation.InspectionObservation, recoveryErr error, commits, enqueueCount int) {
	t.Helper()
	if !errors.Is(recoveryErr, protocol.ErrUnknown) || commits != 0 || enqueueCount != 0 {
		t.Fatalf("unsafe inspection recovery was accepted: observation=%+v err=%v commits=%d enqueues=%d", observation, recoveryErr, commits, enqueueCount)
	}
}

func captureInspectionStagedCommit(t *testing.T, fake *fakeSupervisor, identity protocol.InspectionIdentity, committed *queueobservation.InspectionObservation) InspectionObservationCommit {
	t.Helper()
	return func(candidate queueobservation.InspectionObservation) error {
		*committed = candidate
		assertExactInspectionStagedObservation(t, candidate, identity)
		if !candidate.TerminalEventRegistrationKnown || candidate.TerminalEventRegistered {
			t.Fatalf("external inspection registration state was not preserved: %+v", candidate)
		}
		if enqueueCount := len(stagedInvocations(t, fake, "enqueue")); enqueueCount != 0 {
			t.Fatalf("inspection enqueue ran before commit: %d", enqueueCount)
		}
		return nil
	}
}

func assertExactInspectionStagedObservation(t *testing.T, candidate queueobservation.InspectionObservation, identity protocol.InspectionIdentity) {
	t.Helper()
	if !candidate.Matched || candidate.Job.State != protocol.StateStashed || candidate.Job.ID != 9 || candidate.Job.Group != identity.Group() || candidate.Job.Label == nil || *candidate.Job.Label != identity.Label() {
		t.Fatalf("inspection commit did not receive exact Stashed receipt: %+v", candidate)
	}
}

func TestStagedLaunchCapabilityUsesObservedHelpSurface(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	capability, err := fake.client.StagedLaunchCapability(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !capability.AddStashed || !capability.EnqueueByID {
		t.Fatalf("staged capability was not observed: %+v", capability)
	}
	if len(stagedHelpInvocations(t, fake, "add")) != 1 || len(stagedHelpInvocations(t, fake, "enqueue")) != 1 {
		t.Fatalf("capability did not probe both command surfaces: %+v", commandlog.Read(t, fake.logPath))
	}
}

func TestSubmitStagedUsesRecordedGenerationCapabilityWithoutHelpProbe(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	_, permit, identity, launch := prepareStagedOrdinarySubmission(t, fake)
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	capability := StagedLaunchCapability{AddStashed: true, EnqueueByID: true}
	gate := func(context.Context, supervisorref.SupervisorRef) (SubmissionAuthorization, error) {
		return SubmissionAuthorization{StagedLaunchCapability: &capability}, nil
	}
	var committed queueobservation.Observation
	observation, err := fake.client.SubmitStagedWithGate(context.Background(), permit, launch, gate, captureOrdinaryStagedCommit(t, fake, identity, &committed))
	if err != nil || observation != committed || !observation.Matched {
		t.Fatalf("authorized staged submission failed: observation=%+v committed=%+v err=%v", observation, committed, err)
	}
	if addHelp, enqueueHelp := len(stagedHelpInvocations(t, fake, "add")), len(stagedHelpInvocations(t, fake, "enqueue")); addHelp != 0 || enqueueHelp != 0 {
		t.Fatalf("recorded capability repeated help probes: add=%d enqueue=%d invocations=%+v", addHelp, enqueueHelp, commandlog.Read(t, fake.logPath))
	}
}

func TestSubmitConcurrentInspectionStagedUsesRecordedGenerationCapabilityWithoutHelpProbe(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	launch := protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root, Supervised: true}
	writeStagedInspectionStatusWithLaunch(t, fake, identity, 9, protocol.StateStashed, launch)
	permit := &concurrentInspectionTestPermit{
		inspectionTestPermit: &inspectionTestPermit{
			submissionRoot:       identity.RootID,
			submissionTask:       identity.TaskID,
			submissionSupervisor: fake.client.Binding(),
		},
		queueGroup: "default",
	}
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	capability := StagedLaunchCapability{AddStashed: true, EnqueueByID: true}
	gate := func(context.Context, supervisorref.SupervisorRef) (SubmissionAuthorization, error) {
		return SubmissionAuthorization{StagedLaunchCapability: &capability}, nil
	}
	observation, err := fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claimOf(permit), identity, launch, gate, func(queueobservation.InspectionObservation) error { return nil })
	if err != nil || !observation.Matched {
		t.Fatalf("authorized staged inspection failed: observation=%+v err=%v", observation, err)
	}
	if addHelp, enqueueHelp := len(stagedHelpInvocations(t, fake, "add")), len(stagedHelpInvocations(t, fake, "enqueue")); addHelp != 0 || enqueueHelp != 0 {
		t.Fatalf("recorded inspection capability repeated help probes: add=%d enqueue=%d invocations=%+v", addHelp, enqueueHelp, commandlog.Read(t, fake.logPath))
	}
}

func TestRecoverStagedUsesRecordedGenerationCapabilityWithoutHelpProbe(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	_, _, identity, _ := prepareStagedOrdinarySubmission(t, fake)
	writeStagedOrdinaryStatus(t, fake, identity, 7, protocol.StateStashed, "", "default")
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	capability := StagedLaunchCapability{AddStashed: true, EnqueueByID: true}
	gate := func(context.Context, supervisorref.SupervisorRef) (SubmissionAuthorization, error) {
		return SubmissionAuthorization{StagedLaunchCapability: &capability}, nil
	}
	observation, err := fake.client.RecoverStagedWithGate(context.Background(), identity, 7, gate, func(queueobservation.Observation) error { return nil })
	if err != nil || !observation.Matched || observation.State != protocol.StateStashed {
		t.Fatalf("authorized staged recovery failed: observation=%+v err=%v", observation, err)
	}
	if addHelp, enqueueHelp := len(stagedHelpInvocations(t, fake, "add")), len(stagedHelpInvocations(t, fake, "enqueue")); addHelp != 0 || enqueueHelp != 0 {
		t.Fatalf("recorded recovery capability repeated help probes: add=%d enqueue=%d invocations=%+v", addHelp, enqueueHelp, commandlog.Read(t, fake.logPath))
	}
}

func TestRecoverInspectionStagedUsesRecordedGenerationCapabilityWithoutHelpProbe(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	identity := protocol.InspectionIdentity{RootID: fixture.store.RootID, TaskID: fixture.taskDir.TaskID}
	writeStagedInspectionStatus(t, fake, identity, 9, protocol.StateStashed, "", identity.Group())
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	capability := StagedLaunchCapability{AddStashed: true, EnqueueByID: true}
	gate := func(context.Context, supervisorref.SupervisorRef) (SubmissionAuthorization, error) {
		return SubmissionAuthorization{StagedLaunchCapability: &capability}, nil
	}
	observation, err := fake.client.RecoverInspectionStagedWithGate(context.Background(), identity, 9, gate, func(queueobservation.InspectionObservation) error { return nil })
	if err != nil || !observation.Matched || observation.Job.State != protocol.StateStashed {
		t.Fatalf("authorized staged inspection recovery failed: observation=%+v err=%v", observation, err)
	}
	if addHelp, enqueueHelp := len(stagedHelpInvocations(t, fake, "add")), len(stagedHelpInvocations(t, fake, "enqueue")); addHelp != 0 || enqueueHelp != 0 {
		t.Fatalf("recorded inspection recovery capability repeated help probes: add=%d enqueue=%d invocations=%+v", addHelp, enqueueHelp, commandlog.Read(t, fake.logPath))
	}
}

func TestSubmitStagedCommitsExactStashedReceiptBeforeEnqueue(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	_, permit, identity, launch := prepareStagedOrdinarySubmission(t, fake)
	var committed queueobservation.Observation
	observation, err := fake.client.SubmitStagedWithGate(context.Background(), permit, launch, noApplicationGate(), captureOrdinaryStagedCommit(t, fake, identity, &committed))
	if err != nil {
		t.Fatal(err)
	}
	if observation != committed || observation.State != protocol.StateStashed || observation.NumericTaskID != 7 {
		t.Fatalf("staged ordinary observation changed unexpectedly: committed=%+v returned=%+v", committed, observation)
	}
	if !permit.IsConsumed() {
		t.Fatal("staged add did not consume the submission permit")
	}
	assertInitialOrdinaryStagedCommands(t, fake)
}

func TestSubmitStagedCommitFailureLeavesStashedWithoutEnqueue(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	_, permit, _, launch := prepareStagedOrdinarySubmission(t, fake)
	commitErr := errors.New("receipt write failed")
	observation, err := fake.client.SubmitStagedWithGate(context.Background(), permit, launch, noApplicationGate(), func(candidate queueobservation.Observation) error {
		if candidate.State != protocol.StateStashed || candidate.NumericTaskID != 7 {
			t.Fatalf("commit received the wrong staged row: %+v", candidate)
		}
		return commitErr
	})
	if !errors.Is(err, commitErr) || observation.State != protocol.StateStashed || !observation.Matched {
		t.Fatalf("commit failure lost the Stashed receipt: observation=%+v err=%v", observation, err)
	}
	if got := len(stagedInvocations(t, fake, "add")); got != 1 || len(stagedInvocations(t, fake, "enqueue")) != 0 {
		t.Fatalf("commit failure changed scheduler state: adds=%d enqueues=%d", got, len(stagedInvocations(t, fake, "enqueue")))
	}
}

type pendingStagedAddFixture struct {
	fake     *fakeSupervisor
	scope    *testCallScope
	permit   *taskdir.SubmissionReservation
	identity protocol.Identity
	result   ordinaryRecoveryResult
	release  func() error
}

func newPendingStagedAddFixture(t *testing.T) *pendingStagedAddFixture {
	t.Helper()
	fake := newFakeSupervisor(t, "ok")
	t.Cleanup(func() {
		if err := fake.client.Close(); err != nil {
			t.Error(err)
		}
	})
	addGate := filepath.Join(t.TempDir(), "add-release")
	appendStagedEnvironment(fake, "FAKE_ADD_GATE="+addGate)
	_, permit, identity, launch := prepareStagedOrdinarySubmission(t, fake)
	started := make(chan struct{})
	onStarted := sync.OnceFunc(func() { close(started) })
	fake.client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "started" && slices.Contains(event.Argv, "add") && !slices.Contains(event.Argv, "--help") {
			onStarted()
		}
	}
	scope := newTestCallScope(t, fake.client.options)
	releaseAdd := sync.OnceValue(func() error { return os.WriteFile(addGate, nil, 0o600) })
	scope.onRelease(func() {
		if err := releaseAdd(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := scope.cancelableContext()
	submission := startTestCall(scope, func() ordinaryRecoveryResult {
		observation, err := fake.client.SubmitStagedWithGate(ctx, permit, launch, noApplicationGate(), func(queueobservation.Observation) error {
			return errors.New("gated add reached commit before completion")
		})
		return ordinaryRecoveryResult{observation: observation, err: err}
	})
	awaitEntry(scope, started, submission, "submission did not start its add")
	cancel()
	result := awaitCall(scope, submission, "canceled staged add")
	return &pendingStagedAddFixture{fake: fake, scope: scope, permit: permit, identity: identity, result: result, release: releaseAdd}
}

func (fixture *pendingStagedAddFixture) complete(t *testing.T) {
	t.Helper()
	observation, err := fixture.result.observation, fixture.result.err
	if !errors.Is(err, ErrSubmissionUncertain) || !errors.Is(err, protocol.ErrInFlight) || observation.Pending == nil || observation.Matched {
		t.Fatalf("held add did not retain uncertainty and its Pending: observation=%+v err=%v", observation, err)
	}
	if !fixture.permit.IsConsumed() || len(stagedInvocations(t, fixture.fake, "enqueue")) != 0 {
		t.Fatal("pending add did not consume its permit exclusively before enqueue")
	}
	if err := fixture.release(); err != nil {
		t.Fatal(err)
	}
	if !waitUntil(observation.Pending.Done(), fixture.scope.cutoff) {
		t.Fatal("original add did not finish after release")
	}
	completed, done := observation.Pending.Result()
	if !done || completed.Err != nil || completed.ExitCode != 0 || string(completed.Stdout) != "7\n" {
		t.Fatalf("original pending add did not return its exact ID: %+v", completed)
	}
}

func TestSubmitStagedRecoversPendingAddWithoutDuplicateAdd(t *testing.T) {
	fixture := newPendingStagedAddFixture(t)
	fixture.complete(t)
	writeStagedOrdinaryStatus(t, fixture.fake, fixture.identity, 7, protocol.StateStashed, "", "default")
	var committed queueobservation.Observation
	recovered, recoverErr := fixture.fake.client.RecoverStagedWithGate(fixture.scope.context(), fixture.identity, 7, noApplicationGate(), func(candidate queueobservation.Observation) error {
		committed = candidate
		return nil
	})
	if recoverErr != nil || !recovered.Matched || recovered.State != protocol.StateStashed || recovered.NumericTaskID != 7 || recovered != committed || recovered.Identity.Label() != fixture.identity.Label() || recovered.Identity.SpecSHA256 != fixture.identity.SpecSHA256 || recovered.Identity.MetaSHA256 != fixture.identity.MetaSHA256 {
		t.Fatalf("pending add did not recover its exact staged row: observation=%+v committed=%+v err=%v", recovered, committed, recoverErr)
	}
	if got := len(stagedInvocations(t, fixture.fake, "add")); got != 1 {
		t.Fatalf("add was retried after its Pending: %d actual add invocations", got)
	}
	if got := len(stagedInvocations(t, fixture.fake, "enqueue")); got != 1 {
		t.Fatalf("successful staged add did not enqueue exactly once: %d", got)
	}
}

// holdStagedStep holds the fake's effective add or enqueue (gateVariable
// FAKE_ADD_GATE or FAKE_ENQUEUE_GATE) until the returned release, which test
// cleanup also runs, so that step and no other outlasts any bound.
func holdStagedStep(t *testing.T, fake *fakeSupervisor, gateVariable string) func() {
	t.Helper()
	gate := filepath.Join(t.TempDir(), "step-released")
	appendStagedEnvironment(fake, gateVariable+"="+gate)
	release := sync.OnceValue(func() error { return os.WriteFile(gate, nil, 0o600) })
	t.Cleanup(func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	})
	return func() {
		if err := release(); err != nil {
			t.Fatal(err)
		}
	}
}

// Bounds for the held-step tests. Every unheld fake command must finish
// within one observation bound, and all of them within the call budget
// (PrivateControlTimeout, a fixed multiple of it), even on a loaded host; the
// held step never does.
const (
	// The held add must outlast the whole call budget, so this bound stays
	// modest to keep the test short; it still leaves each unheld probe ten
	// times the former 20ms.
	heldAddObservationTimeout = 200 * time.Millisecond
	// The held enqueue outlasts only its own observation bound.
	heldEnqueueObservationTimeout = time.Second
)

func TestSubmitStagedUnresolvedAddRetainsSubmissionPending(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	releaseAdd := holdStagedStep(t, fake, "FAKE_ADD_GATE")
	fake.client.options.ObservationTimeout = heldAddObservationTimeout
	_, permit, _, launch := prepareStagedOrdinarySubmission(t, fake)
	observation, err := fake.client.SubmitStagedWithGate(context.Background(), permit, launch, noApplicationGate(), func(queueobservation.Observation) error {
		t.Fatal("unresolved add reached application commit")
		return nil
	})
	if !errors.Is(err, ErrSubmissionUncertain) || !errors.Is(err, protocol.ErrInFlight) || observation.Matched || observation.Pending == nil {
		t.Fatalf("unresolved add was not reported safely: observation=%+v err=%v", observation, err)
	}
	if got := len(stagedInvocations(t, fake, "add")); got > 1 || len(stagedInvocations(t, fake, "enqueue")) != 0 {
		t.Fatalf("unresolved add was retried or enqueued while pending: adds=%d enqueues=%d", got, len(stagedInvocations(t, fake, "enqueue")))
	}
	releaseAdd()
	if !awaitPendingNaturally(observation.Pending, hanglimit.Duration) {
		t.Fatal("unresolved add Pending did not settle")
	}
	if got := len(stagedInvocations(t, fake, "add")); got != 1 || len(stagedInvocations(t, fake, "enqueue")) != 0 {
		t.Fatalf("settled unresolved add was retried or enqueued: adds=%d enqueues=%d", got, len(stagedInvocations(t, fake, "enqueue")))
	}
}

func TestSubmitStagedEnqueueTimeoutRetainsReceiptAndPending(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	releaseEnqueue := holdStagedStep(t, fake, "FAKE_ENQUEUE_GATE")
	fake.client.options.ObservationTimeout = heldEnqueueObservationTimeout
	_, permit, _, launch := prepareStagedOrdinarySubmission(t, fake)
	commitCalls := 0
	observation, err := fake.client.SubmitStagedWithGate(context.Background(), permit, launch, noApplicationGate(), func(candidate queueobservation.Observation) error {
		commitCalls++
		if candidate.State != protocol.StateStashed || candidate.NumericTaskID != 7 {
			t.Fatalf("commit received the wrong staged row: %+v", candidate)
		}
		return nil
	})
	if !errors.Is(err, ErrEnqueueUncertain) || !errors.Is(err, protocol.ErrInFlight) || commitCalls != 1 {
		t.Fatalf("enqueue uncertainty was not separated from submission: observation=%+v err=%v commits=%d", observation, err, commitCalls)
	}
	if !observation.Matched || observation.State != protocol.StateStashed || observation.NumericTaskID != 7 || observation.Pending == nil {
		t.Fatalf("enqueue uncertainty lost the matched staged receipt: %+v", observation)
	}
	releaseEnqueue()
	if !awaitPendingNaturally(observation.Pending, hanglimit.Duration) {
		t.Fatal("enqueue Pending did not settle")
	}
	if got := len(stagedInvocations(t, fake, "add")); got != 1 || len(stagedInvocations(t, fake, "enqueue")) != 1 {
		t.Fatalf("enqueue was duplicated or add retried: adds=%d enqueues=%d", got, len(stagedInvocations(t, fake, "enqueue")))
	}
}

func TestSubmitStagedExternalEnqueueRetainsEveryPrivateLease(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "delay-enqueue")
	configureExternalPendingEnqueue(t, fake)
	fixture := newTaskFixture(t, fake.client.Binding())
	ctx := t.Context()
	permit, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseStagedSubmissionPermit(t, permit) })
	launch := protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root, Supervised: true}
	clearStagedInvocationLog(t, fake)
	observation, err := fake.client.SubmitStagedWithGate(ctx, permit, launch, noApplicationGate(), func(queueobservation.Observation) error { return nil })
	if !errors.Is(err, ErrEnqueueUncertain) || observation.Pending == nil {
		t.Fatalf("external ordinary enqueue did not remain pending: observation=%+v err=%v", observation, err)
	}
	assertNoStagedStatusSnapshot(t, fake)
	assertPendingSubmissionLeases(t, fake.client, store.Root, observation.Pending)
}

func TestSubmitConcurrentInspectionExternalEnqueueRetainsEveryPrivateLease(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "delay-enqueue")
	configureExternalPendingEnqueue(t, fake)
	ctx := t.Context()
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	permit := &concurrentInspectionTestPermit{
		inspectionTestPermit: &inspectionTestPermit{
			submissionRoot:       identity.RootID,
			submissionTask:       identity.TaskID,
			submissionSupervisor: fake.client.Binding(),
		},
		queueGroup: "default",
	}
	launch := protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root, Supervised: true}
	clearStagedInvocationLog(t, fake)
	observation, err := fake.client.SubmitConcurrentInspectionStagedWithClaim(ctx, claimOf(permit), identity, launch, noApplicationGate(), func(queueobservation.InspectionObservation) error { return nil })
	if !errors.Is(err, ErrEnqueueUncertain) || observation.Pending == nil {
		t.Fatalf("external inspection enqueue did not remain pending: observation=%+v err=%v", observation, err)
	}
	assertNoStagedStatusSnapshot(t, fake)
	assertPendingSubmissionLeases(t, fake.client, store.Root, observation.Pending)
}

func configureExternalPendingEnqueue(t *testing.T, fake *fakeSupervisor) {
	t.Helper()
	owner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	owner, err = filepath.EvalSymlinks(owner)
	if err != nil {
		t.Fatal(err)
	}
	fake.client.options.ControlOwnerExecutable = owner
	fake.client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "entry" && slices.Contains(event.Argv, "enqueue") && !slices.Contains(event.Argv, "--help") {
			fake.client.options.ObservationTimeout = 20 * time.Millisecond
		}
	}
}

func clearStagedInvocationLog(t *testing.T, fake *fakeSupervisor) {
	t.Helper()
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertNoStagedStatusSnapshot(t *testing.T, fake *fakeSupervisor) {
	t.Helper()
	if got := commandlog.Count(commandlog.Read(t, fake.logPath), "status"); got != 0 {
		t.Fatalf("normal staged submission issued %d queue snapshots, want zero", got)
	}
}

func assertPendingSubmissionLeases(t *testing.T, client *Client, stateRoot string, pending *Pending) {
	t.Helper()
	bootstrapContext, cancelBootstrap := context.WithTimeout(t.Context(), 50*time.Millisecond)
	bootstrapErr := WithBootstrapLock(bootstrapContext, stateRoot, func() error { return nil })
	cancelBootstrap()
	if !errors.Is(bootstrapErr, context.DeadlineExceeded) {
		t.Fatalf("external enqueue released its supervisor generation: %v", bootstrapErr)
	}
	identityContext, cancelIdentity := context.WithTimeout(t.Context(), 50*time.Millisecond)
	identityErr := client.withPrivateQueueIdentityMutation(identityContext, func(context.Context) error { return nil })
	cancelIdentity()
	if !errors.Is(identityErr, context.DeadlineExceeded) {
		t.Fatalf("external enqueue released its queue identity lease: %v", identityErr)
	}
	if !awaitPendingNaturally(pending, hanglimit.Duration) {
		t.Fatal("external enqueue did not finish naturally")
	}
	result, ok := pending.Result()
	if !ok || result.Err != nil || result.ExitCode != 0 {
		t.Fatalf("external enqueue completed unsuccessfully: result=%+v available=%t", result, ok)
	}
	releaseContext, cancelRelease := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelRelease()
	if err := WithBootstrapLock(releaseContext, stateRoot, func() error { return nil }); err != nil {
		t.Fatalf("supervisor generation did not release after enqueue: %v", err)
	}
	if err := client.withPrivateQueueIdentityMutation(releaseContext, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("queue identity lease did not release after enqueue: %v", err)
	}
}
