package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/runnerplan"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/socketfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// PM-C1: the observed generation is still draining. Exclusive repair and
// scheduling, completion, cleanup, and history traversal retain strict gates.
func TestPreparedPrivateMigrationKeepsExclusiveConsumersStrict(t *testing.T) {
	fixture := newBusyPreparedPrivateObservation(t)
	before := fixturefiles.Tree(t, fixture.stateRoot)
	err := WithBootstrapLockContext(t.Context(), fixture.stateRoot, func(ctx context.Context) error {
		if err := fixture.legacy.EnsurePrivateSupervisorBindingWithLock(ctx, fixture.stateRoot); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
			t.Errorf("Ensure accepted draining generation: %v", err)
		}
		client, found, err := PreparePublishedPrivateWithLock(ctx, fixture.stateRoot, fixture.legacy.options)
		if client != nil {
			if closeErr := client.CloseAfterPending(err); closeErr != nil {
				t.Error(closeErr)
			}
		}
		if !found || !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
			t.Errorf("PreparePublished accepted draining generation: found=%t err=%v", found, err)
		}
		binding := fixture.legacy.Binding()
		client, _, ready, err := ProbePrivateGroupsWithBootstrapLock(ctx, binding.ClientExecutable, binding.DaemonExecutable, fixture.stateRoot, fixture.legacy.options)
		if client != nil {
			if closeErr := client.CloseAfterPending(err); closeErr != nil {
				t.Error(closeErr)
			}
		}
		if err != nil || ready {
			t.Errorf("group repair accepted draining generation: ready=%t err=%v", ready, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	assertPreparedPrivateObservationUnchanged(t, fixture, before)
}

func TestPreparedPrivateMigrationKeepsHistoryTraversalStrict(t *testing.T) {
	fixture := newBusyPreparedPrivateObservation(t)
	older := fixture.legacy.Binding()
	older.ConfigDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	before := fixturefiles.Tree(t, fixture.stateRoot)
	_, _, err := ResolvePrivateSupervisorSuccessor(t.Context(), fixture.stateRoot, older)
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Errorf("history traversal accepted incomplete current generation: %v", err)
	}
	assertPreparedPrivateObservationUnchanged(t, fixture, before)
}

func TestPreparedPrivateMigrationResumesDifferentSuccessorAfterDrain(t *testing.T) {
	fixture := newBusyPreparedPrivateObservation(t)
	writePreparedPrivateQueue(t, fixture, false)
	if err := migratePreparedPrivateWriter(t, fixture, fixture.successor); err != nil {
		t.Fatalf("prepared different-generation migration could not resume: %v", err)
	}
	current, found, err := bindingrecord.Read(fixture.stateRoot)
	if err != nil || !found || current != fixture.successor.Binding() {
		t.Errorf("resumed migration published another successor: found=%t err=%v", found, err)
	}
	assertPreparedPrivateIntentAbsent(t, fixture)
	if complete, err := generationhistory.Complete(fixture.stateRoot, current); err != nil || !complete {
		t.Errorf("resumed migration did not finish: complete=%t err=%v", complete, err)
	}
	if _, found, err := migrationhistory.Read(filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory)); err != nil || !found {
		t.Errorf("resumed different-generation migration lost history: found=%t err=%v", found, err)
	}
	supervisorfixture.AssertStarts(t, fixture.stateRoot, 2)
}

func TestPrivateCompletionRetainsBootstrapErrorPrecedence(t *testing.T) {
	fixture := newPreparedPrivateObservationPair(t)
	withPreparedPrivateFaultLock(t, fixture, func() {
		if err := markPrivateBootstrapPending(fixture.stateRoot); err != nil {
			t.Fatal(err)
		}
		fixturefiles.WriteBytes(t, identityrecord.PublicationPath(fixture.stateRoot), []byte("{"))
	})
	before := fixturefiles.Tree(t, fixture.stateRoot)
	for _, allowAlias := range []bool{false, true} {
		complete, err := generationfacts.Complete(fixture.stateRoot, fixture.legacy.Binding(), allowAlias)
		if err != nil || complete {
			t.Errorf("pending bootstrap no longer takes precedence: allowAlias=%t complete=%t err=%v", allowAlias, complete, err)
		}
	}
	assertPreparedPrivateObservationUnchanged(t, fixture, before)
}

func TestPreparedMigrationRefusesAdmissionAndCleanupProbes(t *testing.T) {
	for _, probe := range []struct {
		name string
		run  func(context.Context, string, string, string, Options) (*Client, bool, error)
	}{
		{name: "cleanup", run: ProbePrivate},
		{name: "admission-groups", run: func(ctx context.Context, client, daemon, root string, options Options) (*Client, bool, error) {
			return ProbePrivateGroupsWithGate(ctx, client, daemon, root, options, nil)
		}},
	} {
		t.Run(probe.name, func(t *testing.T) {
			fixture := newBusyPreparedPrivateObservation(t)
			binding := fixture.legacy.Binding()
			before := fixturefiles.Tree(t, fixture.stateRoot)
			client, ready, err := probe.run(t.Context(), binding.ClientExecutable, binding.DaemonExecutable, fixture.stateRoot, fixture.legacy.options)
			if client != nil {
				if closeErr := client.CloseAfterPending(err); closeErr != nil {
					t.Error(closeErr)
				}
			}
			if err != nil || ready {
				t.Errorf("prepared migration granted %s authority: ready=%t err=%v", probe.name, ready, err)
			}
			assertPreparedPrivateObservationUnchanged(t, fixture, before)
		})
	}
}

func TestPreparedMigrationRefusesAdmissionAtLiveEndpoint(t *testing.T) {
	fixture := newBusyPreparedPrivateObservation(t)
	binding := fixture.legacy.Binding()
	listener := socketfixture.Listen(t, binding.Endpoint)
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})
	client, ready, err := ProbePrivateEndpointWithGate(t.Context(), binding.ClientExecutable, binding.DaemonExecutable, fixture.stateRoot, fixture.legacy.options, nil)
	if client != nil {
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if err != nil || ready {
		t.Errorf("live endpoint granted admission during prepared migration: ready=%t err=%v", ready, err)
	}
	assertBusyPreparedPrivateObservation(t, fixture)
}

// preparedPrivateRemovalTasks writes the completed row present and, for the
// absent variant, then removes it, so the generation guard must refuse before
// any label observation could report logical absence.
var preparedPrivateRemovalTasks = []struct {
	name  string
	write func(*testing.T, string) protocol.Identity
}{
	{name: "row-present", write: writeCompletedPrivateRemovalTask},
	{name: "row-absent", write: writeAbsentPrivateRemovalTask},
}

func TestPreparedMigrationRefusesCompletedTaskRemovalFromHeldClient(t *testing.T) {
	for _, removal := range preparedPrivateRemovalTasks {
		t.Run(removal.name, func(t *testing.T) {
			fixture := newBusyPreparedPrivateObservation(t)
			removal.write(t, fixture.stateRoot)
			commands, authorizations := prepareRefusedCleanupObservation(t, fixture.legacy, fixture.stateRoot)
			before := fixturefiles.Tree(t, fixture.stateRoot)
			_, err := startPrivateMaintenancePass(t, fixture.legacy, func() {}).result(t)
			if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
				t.Errorf("held client removed a completed task during prepared migration: %v", err)
			}
			if _, statErr := os.Stat(filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory, "test-kill-task-id")); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("prepared migration permitted a remove command: %v", statErr)
			}
			if commands.Load() != 0 || authorizations.Load() != 0 {
				t.Errorf("prepared migration reached cleanup: commands=%d authorizations=%d", commands.Load(), authorizations.Load())
			}
			assertPreparedPrivateObservationUnchanged(t, fixture, before)
		})
	}
}

func writeCompletedPrivateRemovalTask(t *testing.T, root string) protocol.Identity {
	t.Helper()
	rootID, taskID := preparedPrivateRootID(t, root), strings.Repeat("b", 32)
	numericTaskID := int64(42)
	status := queuefixture.StatusPayload(t, map[string]any{
		"42": queuefixture.StatusJob(numericTaskID, "delegate:"+rootID+":"+taskID, map[string]any{"Done": map[string]any{
			"enqueued_at": queuefixture.StatusTime, "start": queuefixture.StatusTime, "end": queuefixture.StatusTime, "result": "Success",
		}}),
	}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	fixturefiles.WriteBytes(t, filepath.Join(base, "test-status.json"), status)
	fixturefiles.WriteBytes(t, filepath.Join(base, "test-record-kill"), nil)
	return protocol.Identity{
		RootID: rootID, TaskID: taskID, NumericTaskID: &numericTaskID,
		SpecSHA256: strings.Repeat("c", 64), MetaSHA256: strings.Repeat("d", 64),
	}
}

func writeAbsentPrivateRemovalTask(t *testing.T, root string) protocol.Identity {
	t.Helper()
	identity := writeCompletedPrivateRemovalTask(t, root)
	status := queuefixture.StatusPayload(t, map[string]any{}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	fixturefiles.WriteBytes(t, filepath.Join(root, privatepath.SupervisorDirectory, "test-status.json"), status)
	return identity
}

func TestPreparedMigrationRefusesCompletedTaskRemovalThroughRecoveryAlias(t *testing.T) {
	for _, removal := range preparedPrivateRemovalTasks {
		t.Run(removal.name, func(t *testing.T) {
			fixture := newBusyPreparedPrivateObservation(t)
			binding := fixture.legacy.Binding()
			client, _, found, err := recoverPrivateRecoveryBinding(t.Context(), fixture.stateRoot, binding, binding.ClientExecutable, binding.DaemonExecutable, fixture.legacy.options)
			if err != nil || !found || client == nil {
				t.Fatalf("recover prepared alias client: found=%t client=%v err=%v", found, client, err)
			}
			t.Cleanup(func() {
				if closeErr := client.Close(); closeErr != nil {
					t.Error(closeErr)
				}
			})
			if client.RuntimeBinding().ConfigPath != recoverybinding.ConfigPath(fixture.stateRoot) {
				t.Fatal("fixture did not exercise the retained recovery alias")
			}
			removal.write(t, fixture.stateRoot)
			commands, authorizations := prepareRefusedCleanupObservation(t, client, fixture.stateRoot)
			before := fixturefiles.Tree(t, fixture.stateRoot)
			if _, err = startPrivateMaintenancePass(t, client, func() {}).result(t); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
				t.Errorf("alias cleanup did not defer incomplete migration: %v", err)
			}
			if commands.Load() != 0 || authorizations.Load() != 0 {
				t.Errorf("prepared alias reached cleanup: commands=%d authorizations=%d", commands.Load(), authorizations.Load())
			}
			assertPreparedPrivateObservationUnchanged(t, fixture, before)
		})
	}
}

func prepareRefusedCleanupObservation(t *testing.T, client *Client, root string) (*atomic.Int32, *atomic.Int32) {
	t.Helper()
	if err := provision.LockFile(filepath.Join(root, privatepath.SupervisorDirectory), privateQueueMaintenanceLockName); err != nil {
		t.Fatal(err)
	}
	var commands, authorizations atomic.Int32
	client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "entry" {
			commands.Add(1)
		}
	}
	client.options.SuccessfulCleanupAuthorizer = func(ctx context.Context, root string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		authorizations.Add(1)
		return allowSuccessfulCleanupForTest(ctx, root, binding, jobs)
	}
	return &commands, &authorizations
}

func TestCompletedSuccessorAllowsCleanupThroughRecoveredPair(t *testing.T) {
	for _, compatible := range []bool{false, true} {
		t.Run(map[bool]string{false: "published-pair", true: "compatible-pair"}[compatible], func(t *testing.T) {
			checkCompletedSuccessorCleanupThroughRecoveredPair(t, compatible)
		})
	}
}

func checkCompletedSuccessorCleanupThroughRecoveredPair(t *testing.T, compatible bool) {
	t.Helper()
	fixture := newCompletedPrivateSuccessorTestFixture(t, true)
	clientPath, daemonPath := fixture.clientPath, fixture.daemonPath
	if compatible {
		clientPath, daemonPath = supervisorfixture.InstallPair(t, filepath.Join(fixture.base, "compatible"))
		fixturefiles.Remove(t, filepath.Join(fixture.base, "completed"))
	}
	recovery, err := AttemptPrivateRecovery(t.Context(), fixture.stateRoot, fixture.saved, clientPath, daemonPath, fixture.options)
	client := recovery.Client()
	assertPrivateRecoverySucceeded(t, recovery, err)
	fixture.setCleanupClient(client)
	beforeRuntime := client.RuntimeBinding()
	beforePublication := fixturefiles.Read(t, identityrecord.BindingPath(fixture.stateRoot))
	writeCompletedPrivateRemovalTask(t, fixture.stateRoot)
	var authorizations atomic.Int32
	client.options.SuccessfulCleanupAuthorizer = func(ctx context.Context, root string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		authorizations.Add(1)
		if root != fixture.stateRoot || binding != fixture.successor {
			t.Error("cleanup authorization lost the published successor binding")
			return PrivateQueueCleanupPlan{}, protocol.ErrBinding
		}
		return allowSuccessfulCleanupForTest(ctx, root, binding, jobs)
	}
	startPrivateMaintenancePass(t, client, func() {}).requireCompleted(t)
	if authorizations.Load() != 1 || client.Binding() != fixture.saved || client.RuntimeBinding() != beforeRuntime {
		t.Fatal("maintenance changed saved/runtime provenance or repeated authorization")
	}
	if after := fixturefiles.Read(t, identityrecord.BindingPath(fixture.stateRoot)); string(after) != string(beforePublication) {
		t.Fatal("maintenance republished runtime provenance as generation identity")
	}
	path := filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory, "test-kill-task-id")
	if got := strings.TrimSpace(string(fixturefiles.Read(t, path))); got != "42" {
		t.Errorf("cleanup removed task %q, want 42", got)
	}
}

func TestPreparedMigrationRefusesQueuedRunnerMutationFromHeldClient(t *testing.T) {
	fixture := newBusyPreparedPrivateObservation(t)
	rootID, taskID := preparedPrivateRootID(t, fixture.stateRoot), strings.Repeat("b", 32)
	replacement := protocol.RunnerCommandReplacement{
		NumericID: 42, RootID: rootID, TaskID: taskID, Label: "delegate:" + rootID + ":" + taskID,
		RootPath: fixture.stateRoot, OldRunner: filepath.Join(fixture.stateRoot, "old-runner"),
		NewRunner: fixture.legacy.Binding().ClientExecutable,
	}
	job := queuefixture.StatusJob(42, replacement.Label, map[string]any{"Queued": map[string]any{"enqueued_at": queuefixture.StatusTime}})
	job["original_command"], job["command"] = runnerplan.Command(replacement.OldRunner, replacement, false), runnerplan.Command(replacement.OldRunner, replacement, false)
	status := queuefixture.StatusPayload(t, map[string]any{"42": job}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	fixturefiles.WriteBytes(t, filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory, "test-status.json"), status)
	var edited atomic.Bool
	fixture.legacy.options.Observer = func(event protocol.CommandEvent) {
		if slices.Contains(event.Argv, "edit") {
			edited.Store(true)
		}
	}
	before := fixturefiles.Tree(t, fixture.stateRoot)
	if err := fixture.legacy.ReplaceQueuedRunnerCommands(t.Context(), []protocol.RunnerCommandReplacement{replacement}); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Errorf("prepared migration permitted runner repair: %v", err)
	}
	if edited.Load() {
		t.Error("prepared migration reached a queued-command edit")
	}
	assertPreparedPrivateObservationUnchanged(t, fixture, before)
}

func preparedPrivateRootID(t *testing.T, root string) string {
	t.Helper()
	var record rootrecord.RootRecord
	if err := controlrecord.DecodeStrict(fixturefiles.Read(t, filepath.Join(root, "root.json")), &record); err != nil {
		t.Fatal(err)
	}
	if err := rootrecord.ValidateRootRecord(&record); err != nil {
		t.Fatal(err)
	}
	return record.RootID
}
