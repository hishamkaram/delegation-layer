package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type submitStartFailure struct {
	executable string
	hidden     string
	moved      bool
	failed     bool
	err        error
}

func (failure *submitStartFailure) observe(event protocol.CommandEvent) {
	if !slices.Contains(event.Argv, "add") {
		return
	}
	switch event.Stage {
	case "entry":
		failure.err = os.Rename(failure.executable, failure.hidden)
		failure.moved = failure.err == nil
	case "completed":
		if event.PID != 0 {
			return
		}
		failure.failed = true
		if failure.moved {
			restoreErr := os.Rename(failure.hidden, failure.executable)
			failure.err = errors.Join(failure.err, restoreErr)
			failure.moved = restoreErr != nil
		}
	}
}

func (failure *submitStartFailure) restore() error {
	if !failure.moved {
		return nil
	}
	err := os.Rename(failure.hidden, failure.executable)
	if err == nil {
		failure.moved = false
	}
	return err
}

func TestSubmitConsumesOnePermitAndUsesLiteralArguments(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	prepared, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	record, err := prepared.Record()
	if err != nil {
		t.Fatal(err)
	}
	var committed queueobservation.Observation
	observation, err := fake.client.SubmitStagedWithGate(context.Background(), prepared, protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root, Supervised: true}, noApplicationGate(), captureOrdinaryStagedCommit(t, fake, identityFromRecord(record), &committed))
	if err != nil {
		t.Fatal(err)
	}
	if !observation.Matched || observation.NumericTaskID != 7 || observation.State != protocol.StateStashed || observation != committed {
		t.Fatalf("submission did not return its committed Stashed receipt: returned=%+v committed=%+v", observation, committed)
	}
	if !prepared.IsConsumed() {
		t.Fatal("staged add did not consume the submission permit")
	}
	if marker, markerErr := fixture.taskDir.ReadSubmission(); markerErr != nil || *marker != *record {
		t.Fatalf("submission marker after the add = %+v, %v; want the reserved record", marker, markerErr)
	}
	if err := prepared.Release(); err != nil {
		t.Fatal(err)
	}
	adds := stagedInvocations(t, fake, "add")
	want := []string{"-c", fake.configPath, "add", "--escape", "--stashed", "--label", record.Label, "--print-task-id", "--", fake.executable, "--guardian", "--supervised", "--root", fixture.store.Root, record.TaskID}
	if len(adds) != 1 || !slices.Equal(adds[0], want) {
		t.Fatalf("literal add argv changed or repeated: got=%q want=%q", adds, want)
	}
	assertInitialOrdinaryStagedCommands(t, fake)
	if invocations := commandlog.Read(t, fake.logPath); commandlog.Count(invocations, "status") != 0 {
		t.Fatalf("successful add triggered a queue-wide status scan: %+v", invocations)
	}
}

func TestSubmitWithGateRejectsBeforePueueAdd(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	saved := fake.client.Binding()
	saved.ResolutionCwd = filepath.Join(t.TempDir(), "predecessor")
	fake.client.binding = saved
	fixture := newTaskFixture(t, fake.client.Binding())
	prepared, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	gateErr := errors.New("submission generation drift")
	gateCalls := 0
	observation, err := fake.client.SubmitStagedWithGate(
		context.Background(),
		prepared,
		protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root},
		func(_ context.Context, binding supervisorref.SupervisorRef) (SubmissionAuthorization, error) {
			gateCalls++
			if binding != fake.client.RuntimeBinding() || binding == fake.client.Binding() {
				t.Fatalf("submission gate received durable binding instead of active runtime: got=%+v durable=%+v runtime=%+v", binding, fake.client.Binding(), fake.client.RuntimeBinding())
			}
			return SubmissionAuthorization{}, gateErr
		},
		func(queueobservation.Observation) error {
			t.Error("gate refusal reached the staged commit")
			return nil
		},
	)
	if !errors.Is(err, gateErr) || observation.Matched {
		t.Fatalf("gate refusal was not returned before admission: observation=%+v err=%v", observation, err)
	}
	if gateCalls != 1 {
		t.Fatalf("submission gate calls=%d, want one", gateCalls)
	}
	if prepared.IsConsumed() {
		t.Fatal("submission gate consumed the permit before pueue add")
	}
	requireNoStagedSubmissionMarker(t, fixture.taskDir, "after a gate refusal")
	if len(stagedInvocations(t, fake, "add")) != 0 || len(stagedInvocations(t, fake, "enqueue")) != 0 {
		t.Fatal("gate refusal reached the pueue add or enqueue command")
	}
	if err := prepared.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestSubmitCustomRunnerOmitsSupervisedMarker(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	prepared, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	record, err := prepared.Record()
	if err != nil {
		t.Fatal(err)
	}
	var committed queueobservation.Observation
	if _, err = fake.client.SubmitStagedWithGate(context.Background(), prepared, protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root}, noApplicationGate(), captureOrdinaryStagedCommit(t, fake, identityFromRecord(record), &committed)); err != nil {
		t.Fatal(err)
	}
	if err = prepared.Release(); err != nil {
		t.Fatal(err)
	}
	adds := stagedInvocations(t, fake, "add")
	want := []string{"-c", fake.configPath, "add", "--escape", "--stashed", "--label", record.Label, "--print-task-id", "--", fake.executable, "--root", fixture.store.Root, record.TaskID}
	if len(adds) != 1 || !slices.Equal(adds[0], want) {
		t.Fatalf("custom runner add argv changed: got=%q want=%q", adds, want)
	}
}

func TestSubmitNeverRetriesAfterUncertainAdmission(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	client, err := NewClient(fake.client.Binding(), Options{
		Environment: append(append([]string{}, fake.environment...), "FAKE_ADD_ID=not-a-task-id"),
	})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	commit := func(queueobservation.Observation) error {
		t.Error("an add without a task ID reached the staged commit")
		return nil
	}
	observation, err := client.SubmitStagedWithGate(context.Background(), prepared, protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root}, noApplicationGate(), commit)
	if !errors.Is(err, protocol.ErrUnknown) || !errors.Is(err, ErrSubmissionUncertain) || observation.Matched {
		t.Fatalf("lost admission was treated as success: %+v %v", observation, err)
	}
	if _, err := client.SubmitStagedWithGate(context.Background(), prepared, protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root}, noApplicationGate(), commit); !errors.Is(err, task.ErrPermitAlreadyUsed) {
		t.Fatalf("second add did not stop at consumed permit: %v", err)
	}
	if err := prepared.Release(); err != nil {
		t.Fatal(err)
	}
	if len(stagedInvocations(t, fake, "add")) != 1 || len(stagedInvocations(t, fake, "enqueue")) != 0 {
		t.Fatal("uncertain admission retried add or enqueued an unknown row")
	}
}

func TestSubmitPreflightFailureIsNotSubmissionUncertain(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	prepared, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	observation, err := fake.client.SubmitStagedWithGate(context.Background(), prepared, protocol.Launch{RunnerExecutable: fake.executable, RootPath: "relative"}, noApplicationGate(), func(queueobservation.Observation) error {
		t.Error("invalid launch reached the staged commit")
		return nil
	})
	if err == nil || errors.Is(err, ErrSubmissionUncertain) || observation.Matched {
		t.Fatalf("preflight failure was reported as a possible submission: %+v %v", observation, err)
	}
	if commandlog.Count(commandlog.Read(t, fake.logPath), "add") != 0 {
		t.Fatal("invalid launch reached the pueue add command")
	}
	if err := prepared.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestSubmitStartFailureIsNotSubmissionUncertain(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	prepared, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	injectedFailure := &submitStartFailure{
		executable: fake.executable,
		hidden:     filepath.Join(filepath.Dir(fake.executable), "pueue-unavailable"),
	}
	fake.client.options.Observer = injectedFailure.observe
	t.Cleanup(func() {
		if cleanupErr := injectedFailure.restore(); cleanupErr != nil {
			t.Errorf("restore fake supervisor after start failure: %v", cleanupErr)
		}
	})

	observation, err := fake.client.SubmitStagedWithGate(context.Background(), prepared, protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root}, recordedStagedCapabilityGate(), func(queueobservation.Observation) error {
		t.Error("a supervisor that never started reached the staged commit")
		return nil
	})
	if injectedFailure.err != nil {
		t.Fatalf("inject or restore supervisor start failure: %v", injectedFailure.err)
	}
	if !injectedFailure.failed || err == nil || errors.Is(err, protocol.ErrUnknown) || errors.Is(err, ErrSubmissionUncertain) || observation.Matched {
		t.Fatalf("definite process start failure was reported as uncertain: observation=%+v err=%v", observation, err)
	}
	if invocations := commandlog.Read(t, fake.logPath); commandlog.Count(invocations, "add") != 0 || commandlog.Count(invocations, "enqueue") != 0 {
		t.Fatal("pueue add or enqueue ran despite the supervisor process failing to start")
	}
	if err := prepared.Release(); err != nil {
		t.Fatal(err)
	}
}

// The submission marker is published immediately before the add. A marker
// whose barrier fails is uncertain, so the add never starts and the failure
// is not an uncertain admission; the linked marker stays as evidence.
func TestSubmitMarkerProofFailureStartsNoAdd(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	reservation, err := fixture.taskDir.ReserveSubmissionContext(t.Context(), fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseStagedSubmissionPermit(t, reservation) })
	fixture.store.SetFaultInjector(&stagedMarkerBarrierFault{marker: filepath.Join(fixture.taskDir.Dir, "submit.json")})
	t.Cleanup(func() { fixture.store.SetFaultInjector(nil) })
	observation, err := fake.client.SubmitStagedWithGate(t.Context(), reservation, protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root}, noApplicationGate(), func(queueobservation.Observation) error {
		t.Error("an unproven marker reached the staged commit")
		return nil
	})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, ErrSubmissionUncertain) || observation.Matched {
		t.Fatalf("submission over an unproven marker = %+v, %v; want uncertain durability without an add", observation, err)
	}
	if len(stagedInvocations(t, fake, "add")) != 0 || len(stagedInvocations(t, fake, "enqueue")) != 0 {
		t.Fatalf("an unproven marker started pueue add or enqueue: %+v", commandlog.Read(t, fake.logPath))
	}
	if _, err = fixture.taskDir.ReadSubmission(); err != nil {
		t.Fatalf("linked marker after its failed barrier = %v, want it preserved", err)
	}
}

type stagedMarkerBarrierFault struct {
	faultfixture.BaseFaultInjector
	marker string
}

func (f *stagedMarkerBarrierFault) OnPostLinkDirBarrier(destination string) error {
	if destination == f.marker {
		return errors.New("injected submission marker barrier failure")
	}
	return nil
}

// noApplicationGate is the explicit nil gate for tests whose subject is the
// supervisor transport rather than application admission. The private Drain
// fence and binding check still run; application gating has its own tests.
func noApplicationGate() SubmissionGate {
	return nil
}

// recordedStagedCapabilityGate accepts with the staged launch capability
// already recorded, as the application gate does for a settled generation.
// The submission then issues no help probe, so its first add is the real one.
func recordedStagedCapabilityGate() SubmissionGate {
	return func(context.Context, supervisorref.SupervisorRef) (SubmissionAuthorization, error) {
		return SubmissionAuthorization{StagedLaunchCapability: &StagedLaunchCapability{AddStashed: true, EnqueueByID: true}}, nil
	}
}
