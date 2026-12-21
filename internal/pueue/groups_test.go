package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/eventstore"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/inspectionpermit"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestCreateInspectionGroupUsesDerivedLiteralAndOnePermit(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	rootID := strings.Repeat("a", 32)
	permit := &inspectionTestPermit{groupRoot: rootID, groupSupervisor: fake.client.Binding()}
	result, err := fake.client.CreateInspectionGroup(context.Background(), permit, rootID)
	if err != nil || result.ExitCode != 0 || permit.calls != 1 {
		t.Fatalf("group creation failed: result=%+v err=%v permit_calls=%d", result, err, permit.calls)
	}
	var group []string
	for _, invocation := range commandlog.Read(t, fake.logPath) {
		if len(invocation) > 2 && invocation[2] == "group" {
			group = invocation
		}
	}
	want := []string{"-c", fake.configPath, "group", "add", "--parallel", "1", protocol.InspectionGroup(rootID)}
	if !slices.Equal(group, want) {
		t.Fatalf("wrong group argv: got=%q want=%q", group, want)
	}
}

func TestInspectionPermitAcceptsSupervisorInstallProvenanceDrift(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	candidate := fake.client.Binding()
	candidate.ClientExecutable = "/old/install/pueue"
	candidate.ObservedVersion = "pueue " + testsupport.FixtureVersion
	if err := inspectionpermit.Supervisor(candidate, fake.client.Binding()); err != nil {
		t.Fatalf("same private supervisor identity rejected after install provenance changed: %v", err)
	}
}

func TestCreateInspectionGroupRejectsPermitIdentityAndBindingBeforeObservation(t *testing.T) {
	rootID := strings.Repeat("a", 32)
	for _, testCase := range []struct {
		name   string
		mutate func(*inspectionTestPermit, supervisorref.SupervisorRef)
		want   error
	}{
		{
			name: "wrong root",
			mutate: func(permit *inspectionTestPermit, _ supervisorref.SupervisorRef) {
				permit.groupRoot = strings.Repeat("b", 32)
			},
			want: taskfault.ErrIdentityMismatch,
		},
		{
			name: "wrong supervisor",
			mutate: func(permit *inspectionTestPermit, binding supervisorref.SupervisorRef) {
				binding.ConfigDigest = taskdigest.ComputeSHA256([]byte("wrong-config"))
				permit.groupSupervisor = binding
			},
			want: protocol.ErrBinding,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fake := newInspectionSupervisor(t, "ok")
			permit := &inspectionTestPermit{groupRoot: rootID, groupSupervisor: fake.client.Binding()}
			testCase.mutate(permit, fake.client.Binding())
			if _, err := fake.client.CreateInspectionGroup(context.Background(), permit, rootID); !errors.Is(err, testCase.want) {
				t.Fatalf("unsafe group permit was accepted: %v", err)
			}
			if permit.calls != 0 || inspectionMutationCount(t, fake) != 0 {
				t.Fatalf("group permit mismatch consumed or observed supervisor: calls=%d invocations=%+v", permit.calls, commandlog.Read(t, fake.logPath))
			}
		})
	}
}

func TestCreateInspectionGroupRejectsInvalidRootBeforeMutation(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	permit := &inspectionTestPermit{}
	if _, err := fake.client.CreateInspectionGroup(context.Background(), permit, "invalid"); !errors.Is(err, recordid.ErrInvalidRootID) {
		t.Fatalf("invalid root was accepted: %v", err)
	}
	if permit.calls != 0 || commandlog.Count(commandlog.Read(t, fake.logPath), "group") != 0 {
		t.Fatalf("invalid root consumed or mutated: calls=%d invocations=%+v", permit.calls, commandlog.Read(t, fake.logPath))
	}
}

func TestSubmitInspectionUsesFixedWorkerArgumentsAndReconciles(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	prepared, err := fixture.taskDir.PrepareSubmission(fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	record, err := prepared.Record()
	if err != nil {
		t.Fatal(err)
	}
	if releaseErr := prepared.Release(); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	identity := protocol.InspectionIdentity{RootID: record.RootID, TaskID: record.TaskID}
	writeInspectionStatus(t, fake, identity, 9, protocol.StateQueued)
	permit := &inspectionTestPermit{
		submissionRoot:       identity.RootID,
		submissionTask:       identity.TaskID,
		submissionSupervisor: fake.client.Binding(),
	}
	var committed queueobservation.InspectionObservation
	observation, err := fake.client.SubmitInspectionStagedWithClaim(context.Background(), claimOf(permit), identity, protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root}, noApplicationGate(), captureInspectionStagedCommit(t, fake, identity, &committed))
	if err != nil {
		t.Fatal(err)
	}
	if permit.calls != 1 || observation != committed || observation.Identity.NumericTaskID == nil || *observation.Identity.NumericTaskID != 9 {
		t.Fatalf("inspection admission did not return its committed Stashed receipt: observation=%+v committed=%+v permit_calls=%d", observation, committed, permit.calls)
	}
	adds := stagedInvocations(t, fake, "add")
	want := []string{"-c", fake.configPath, "add", "--escape", "--stashed", "--group", identity.Group(), "--label", identity.Label(), "--print-task-id", "--", fake.executable, "--inspection", "--root", fixture.store.Root, identity.TaskID}
	if len(adds) != 1 || !slices.Equal(adds[0], want) {
		t.Fatalf("wrong or repeated inspection worker argv: got=%q want=%q", adds, want)
	}
	assertExactInspectionEnqueue(t, fake)
	reconciled, err := fake.client.ReconcileInspection(context.Background(), observation.Identity)
	if err != nil || !reconciled.Matched || reconciled.Job.ID != 9 || reconciled.Job.State != protocol.StateQueued {
		t.Fatalf("enqueued inspection was not reconciled from the queue: observation=%+v err=%v", reconciled, err)
	}
}

func assertExactInspectionEnqueue(t *testing.T, fake *fakeSupervisor) {
	t.Helper()
	if enqueues := stagedInvocations(t, fake, "enqueue"); len(enqueues) != 1 || !slices.Equal(enqueues[0], []string{"-c", fake.configPath, "enqueue", "9"}) {
		t.Fatalf("wrong exact inspection enqueue: %+v", enqueues)
	}
}

func TestSubmitConcurrentInspectionUsesAddReceiptWithoutQueueSnapshot(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	permit := &concurrentInspectionTestPermit{inspectionTestPermit: &inspectionTestPermit{
		submissionRoot:       identity.RootID,
		submissionTask:       identity.TaskID,
		submissionSupervisor: fake.client.Binding(),
	}, queueGroup: "default"}
	var committed queueobservation.InspectionObservation
	observation, err := fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claimOf(permit), identity, protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root, Supervised: true}, recordedStagedCapabilityGate(), func(candidate queueobservation.InspectionObservation) error {
		committed = candidate
		if enqueues := commandlog.Count(commandlog.Read(t, fake.logPath), "enqueue"); enqueues != 0 {
			t.Errorf("concurrent inspection enqueue ran before commit: %d", enqueues)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if observation != committed {
		t.Fatalf("concurrent inspection returned a receipt it did not commit: observation=%+v committed=%+v", observation, committed)
	}
	assertConcurrentInspectionAddReceipt(t, fake, store, identity, permit, observation)
}

func TestSubmitConcurrentInspectionCarriesTerminalEventRegistrationFailure(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	if err := os.WriteFile(filepath.Join(store.Root, privatepath.SupervisorDirectory, eventstore.TicketDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	permit := &concurrentInspectionTestPermit{inspectionTestPermit: &inspectionTestPermit{
		submissionRoot:       identity.RootID,
		submissionTask:       identity.TaskID,
		submissionSupervisor: fake.client.Binding(),
	}, queueGroup: "default"}
	var committed queueobservation.InspectionObservation
	observation, err := fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claimOf(permit), identity, protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root, Supervised: true}, noApplicationGate(), func(candidate queueobservation.InspectionObservation) error {
		committed = candidate
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !observation.Matched || !observation.TerminalEventRegistrationKnown || observation.TerminalEventRegistered || observation != committed {
		t.Fatalf("failed terminal-event registration was not carried as per-submission state: observation=%+v committed=%+v", observation, committed)
	}
	if permit.calls != 1 || len(stagedInvocations(t, fake, "add")) != 1 || len(stagedInvocations(t, fake, "enqueue")) != 1 {
		t.Fatalf("failed terminal-event registration changed create-once submission: calls=%d invocations=%+v", permit.calls, commandlog.Read(t, fake.logPath))
	}
}

func TestSubmitConcurrentInspectionWithGateRejectsBeforeAddOrPermitConsumption(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	permit := &concurrentInspectionTestPermit{inspectionTestPermit: &inspectionTestPermit{
		submissionRoot:       identity.RootID,
		submissionTask:       identity.TaskID,
		submissionSupervisor: fake.client.Binding(),
	}, queueGroup: "default"}
	gateErr := errors.New("inspection generation drift")
	gateCalls := 0
	observation, err := fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claimOf(permit),
		identity,
		protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root, Supervised: true},
		func(_ context.Context, binding supervisorref.SupervisorRef) (SubmissionAuthorization, error) {
			gateCalls++
			if binding != fake.client.Binding() {
				t.Fatalf("inspection gate received the wrong binding: %+v", binding)
			}
			return SubmissionAuthorization{}, gateErr
		},
		func(queueobservation.InspectionObservation) error {
			t.Error("inspection gate refusal reached the staged commit")
			return nil
		},
	)
	if !errors.Is(err, gateErr) || observation.Matched {
		t.Fatalf("inspection gate refusal was not returned before admission: observation=%+v err=%v", observation, err)
	}
	if gateCalls != 1 {
		t.Fatalf("inspection gate calls=%d, want one", gateCalls)
	}
	if permit.calls != 0 {
		t.Fatalf("inspection permit consumed before add: calls=%d", permit.calls)
	}
	if invocations := commandlog.Read(t, fake.logPath); commandlog.Count(invocations, "add") != 0 || commandlog.Count(invocations, "enqueue") != 0 {
		t.Fatal("inspection gate refusal reached the pueue add or enqueue command")
	}
}

func assertConcurrentInspectionAddReceipt(t *testing.T, fake *fakeSupervisor, store *taskdir.Store, identity protocol.InspectionIdentity, permit *concurrentInspectionTestPermit, observation queueobservation.InspectionObservation) {
	t.Helper()
	if permit.calls != 1 {
		t.Fatalf("concurrent inspection permit calls=%d, want one", permit.calls)
	}
	if !observation.Matched || observation.Job.ID != 9 || observation.Job.State != protocol.StateStashed || observation.Job.Group != "default" {
		t.Fatalf("concurrent inspection admission did not retain its add receipt: observation=%+v", observation)
	}
	if observation.Identity.NumericTaskID == nil || *observation.Identity.NumericTaskID != 9 {
		t.Fatalf("concurrent inspection admission lost its numeric receipt: observation=%+v", observation)
	}
	if !observation.TerminalEventRegistrationKnown || !observation.TerminalEventRegistered {
		t.Fatalf("concurrent inspection admission lost terminal event registration state: observation=%+v", observation)
	}
	assertConcurrentInspectionCommands(t, fake, store, identity)
}

func assertConcurrentInspectionCommands(t *testing.T, fake *fakeSupervisor, store *taskdir.Store, identity protocol.InspectionIdentity) {
	t.Helper()
	invocations := commandlog.Read(t, fake.logPath)
	if got := commandlog.Count(invocations, "status"); got != 0 {
		t.Fatalf("concurrent inspection took %d queue-wide status snapshots: %+v", got, invocations)
	}
	if got := commandlog.Count(invocations, "add"); got != 1 {
		t.Fatalf("concurrent inspection did not submit exactly one worker: %+v", invocations)
	}
	var add []string
	for _, invocation := range invocations {
		if len(invocation) > 2 && invocation[2] == "add" {
			add = invocation
		}
	}
	want := []string{"-c", fake.configPath, "add", "--escape", "--stashed", "--group", "default", "--label", identity.Label(), "--print-task-id", "--", fake.executable, "--inspection", "--guardian", "--supervised", "--root", store.Root, identity.TaskID}
	if !slices.Equal(add, want) {
		t.Fatalf("wrong concurrent inspection argv: got=%q want=%q", add, want)
	}
	assertExactInspectionEnqueue(t, fake)
}

func TestSubmitConcurrentInspectionRejectsIneligibleRouteBeforeSupervisorCommand(t *testing.T) {
	t.Run("named group", testSubmitConcurrentInspectionRejectsNamedGroup)
	t.Run("external default group", testSubmitConcurrentInspectionRejectsExternalDefaultGroup)
	t.Run("different private root", testSubmitConcurrentInspectionRejectsDifferentPrivateRoot)
}

func assertConcurrentInspectionRejected(t *testing.T, fake *fakeSupervisor, permit inspectionTestSubmissionPermit, identity protocol.InspectionIdentity, launch protocol.Launch, wantErr error) {
	t.Helper()
	commit := func(queueobservation.InspectionObservation) error {
		t.Error("an ineligible concurrent route reached the staged commit")
		return nil
	}
	if _, err := fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claimOf(permit), identity, launch, noApplicationGate(), commit); !errors.Is(err, wantErr) {
		t.Fatalf("concurrent route returned %v, want %v", err, wantErr)
	}
	invocations := commandlog.Read(t, fake.logPath)
	if permit.inspectionCallCount() != 0 || len(invocations) != 0 {
		t.Fatalf("concurrent route consumed authority or contacted the supervisor: calls=%d invocations=%+v", permit.inspectionCallCount(), invocations)
	}
}

func testSubmitConcurrentInspectionRejectsNamedGroup(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32)}
	permit := &inspectionTestPermit{
		submissionRoot:       identity.RootID,
		submissionTask:       identity.TaskID,
		submissionSupervisor: fake.client.Binding(),
	}
	assertConcurrentInspectionRejected(t, fake, permit, identity, protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root}, taskfault.ErrIdentityMismatch)
}

func testSubmitConcurrentInspectionRejectsExternalDefaultGroup(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	permit := &concurrentInspectionTestPermit{inspectionTestPermit: &inspectionTestPermit{
		submissionRoot:       identity.RootID,
		submissionTask:       identity.TaskID,
		submissionSupervisor: fake.client.Binding(),
	}, queueGroup: "default"}
	assertConcurrentInspectionRejected(t, fake, permit, identity, protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root}, protocol.ErrConfiguration)
}

func testSubmitConcurrentInspectionRejectsDifferentPrivateRoot(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	other, err := taskdir.InitStore(filepath.Join(testsupport.CanonicalTemp(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := other.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := protocol.InspectionIdentity{RootID: other.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	permit := &concurrentInspectionTestPermit{inspectionTestPermit: &inspectionTestPermit{
		submissionRoot:       identity.RootID,
		submissionTask:       identity.TaskID,
		submissionSupervisor: fake.client.Binding(),
	}, queueGroup: "default"}
	assertConcurrentInspectionRejected(t, fake, permit, identity, protocol.Launch{RunnerExecutable: fake.executable, RootPath: other.Root}, taskfault.ErrIdentityMismatch)
	if store.Root == other.Root {
		t.Fatal("test did not construct distinct private roots")
	}
}

// TestSubmitInspectionRejectsClaimedPermitBindingsBeforeAdd protects the
// claimed permit: one bound to another root, task, target or supervisor is
// refused unconsumed before any add.
func TestSubmitInspectionRejectsClaimedPermitBindingsBeforeAdd(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		mutate func(*inspectionTestPermit, *protocol.InspectionIdentity, supervisorref.SupervisorRef)
		want   error
	}{
		{
			name: "wrong root",
			mutate: func(permit *inspectionTestPermit, _ *protocol.InspectionIdentity, _ supervisorref.SupervisorRef) {
				permit.submissionRoot = strings.Repeat("c", 32)
			},
			want: taskfault.ErrIdentityMismatch,
		},
		{
			name: "wrong task",
			mutate: func(permit *inspectionTestPermit, _ *protocol.InspectionIdentity, _ supervisorref.SupervisorRef) {
				permit.submissionTask = strings.Repeat("c", 32)
			},
			want: taskfault.ErrIdentityMismatch,
		},
		{
			name: "unexpected target",
			mutate: func(_ *inspectionTestPermit, candidate *protocol.InspectionIdentity, _ supervisorref.SupervisorRef) {
				id := int64(7)
				candidate.NumericTaskID = &id
			},
			want: taskfault.ErrIdentityMismatch,
		},
		{
			name: "wrong supervisor",
			mutate: func(permit *inspectionTestPermit, _ *protocol.InspectionIdentity, binding supervisorref.SupervisorRef) {
				binding.ConfigDigest = taskdigest.ComputeSHA256([]byte("wrong-config"))
				permit.submissionSupervisor = binding
			},
			want: protocol.ErrBinding,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fake := newInspectionSupervisor(t, "ok")
			fixture := newTaskFixture(t, fake.client.Binding())
			identity := protocol.InspectionIdentity{RootID: fixture.store.RootID, TaskID: strings.Repeat("b", 32)}
			writeInspectionStatus(t, fake, identity, 9, protocol.StateQueued)
			candidate := identity
			permit := &inspectionTestPermit{
				submissionRoot:       identity.RootID,
				submissionTask:       identity.TaskID,
				submissionSupervisor: fake.client.Binding(),
			}
			testCase.mutate(permit, &candidate, fake.client.Binding())
			commit := func(queueobservation.InspectionObservation) error {
				t.Error("an unsafe submission permit reached the staged commit")
				return nil
			}
			launch := protocol.Launch{RunnerExecutable: fake.executable, RootPath: fixture.store.Root}
			if _, err := fake.client.SubmitInspectionStagedWithClaim(context.Background(), claimOf(permit), candidate, launch, noApplicationGate(), commit); !errors.Is(err, testCase.want) {
				t.Fatalf("unsafe submission permit was accepted: %v", err)
			}
			if adds := stagedInvocations(t, fake, "add"); permit.calls != 0 || len(adds) != 0 {
				t.Fatalf("submission permit mismatch was consumed or added: calls=%d adds=%+v", permit.calls, adds)
			}
		})
	}
}
