package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/groupmigration"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebindstore"
	statusfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/supervisorfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func continuationSupervisorOptions(deps Dependencies) supervisorconfiguration.ContinuationOptions {
	return supervisorconfiguration.ContinuationOptions{
		Options: deps.SupervisorOptions, InitialExecutable: deps.InitialSupervisorExecutable, Environment: deps.Environment,
		OpenStore: func(ctx context.Context, root string) (*taskdir.Store, error) {
			return openStoreContext(ctx, root, deps.storeDependencies(), false)
		},
	}
}

func TestLegacyActiveWorkIncludesUnsafeJobStates(t *testing.T) {
	if got := supervisormaintenance.QueueActivity(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{{Group: "default", State: queueprotocol.StateRunning}}}.Jobs); got != "present" {
		t.Fatalf("running ordinary work was not reported: %q", got)
	}
	if got := supervisormaintenance.QueueActivity(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{{Group: "default", State: queueprotocol.StateUnknown}}}.Jobs); got != "unknown" {
		t.Fatalf("unknown legacy work was reported as observed activity: %q", got)
	}
	if got := supervisormaintenance.QueueActivity(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{{Group: "default", State: queueprotocol.StateEnded}}}.Jobs); got != "none" {
		t.Fatalf("ended work was reported as active: %q", got)
	}
}

func TestAuthorizePrivateSuccessfulCleanupOwnsAllEvidenceFamilies(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	root := store.Root
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := queuecleanup.AuthorizeSuccessful(context.Background(), root, supervisorref.SupervisorRef{}, nil); err != nil {
		t.Fatalf("empty state root was not authorizable: %v", err)
	}
	taskID := strings.Repeat("a", 32)
	if err := os.MkdirAll(filepath.Join(root, "tasks", taskID), 0o700); err != nil {
		t.Fatal(err)
	}
	if plan, err := queuecleanup.AuthorizeSuccessful(context.Background(), root, supervisorref.SupervisorRef{}, nil); err != nil || len(plan.RemoveIDs) != 0 || plan.Settling {
		t.Fatalf("unrelated incomplete history affected empty queue cleanup: plan=%+v err=%v", plan, err)
	}
}

func TestLegacyEndedDelegateJobRequiresPublicationEvidence(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	supervisor, _ := inspectionfixture.NewBlockingSupervisor(t, store.RootID)
	legacy := grouprecord.GroupRequestRecord{
		RootID: store.RootID, Supervisor: supervisor.Binding(),
		Name: (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group(), ParallelTasks: 1,
	}
	job := queuestatus.Job{
		ID:    7,
		State: queueprotocol.StateEnded,
	}
	label := "delegate:" + store.RootID + ":" + strings.Repeat("a", 32)
	job.Label = &label
	if err := queuecleanup.New().InspectEndedJob(context.Background(), store, legacy, job); !errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("ended Delegate job without publication evidence was accepted: %v", err)
	}
}

func TestLegacyEndedInspectionJobUsesInspectionJournalEvidence(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	request.TaskID = strings.Repeat("b", 32)
	supervisor, _ := inspectionfixture.NewBlockingSupervisor(t, store.RootID)
	digest := strings.Repeat("a", 64)
	openedAt := time.Unix(100, 0).UTC()
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1",
		DefinitionSHA256:   digest,
		HelperExecutable:   "/usr/bin/true",
		HelperSHA256:       digest,
		WorkerExecutable:   "/usr/bin/true",
		WorkerSHA256:       digest,
		Supervisor:         supervisor.Binding(),
	}, openedAt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	submission, err := operation.ClaimSubmission(openedAt.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = submission.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	start, err := operation.ClaimStart(openedAt.Add(2 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.Complete(inspectioncontract.ResultUnavailable, nil, openedAt.Add(3*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(7); err != nil {
		t.Fatal(err)
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}

	job := queuestatus.Job{ID: 7, State: queueprotocol.StateEnded}
	label := (queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: request.TaskID}).Label()
	job.Label = &label
	job.Group = (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group()
	legacy := grouprecord.GroupRequestRecord{
		RootID: store.RootID, Supervisor: supervisor.Binding(),
		Name: job.Group, ParallelTasks: 1,
	}
	if err = queuecleanup.New().PrepareEndedInspectionEvidence(t.Context(), store, legacy, request.TaskID, job); err != nil {
		t.Fatal(err)
	}
	if err = queuecleanup.New().InspectEndedJob(context.Background(), store, legacy, job); err != nil {
		t.Fatalf("completed inspection was not accepted from its journal: %v", err)
	}

	assertPrivateCleanupSelectsOnlyProvenRows(t, store, supervisor.Binding(), job)

	wrongGroup := legacy
	wrongGroup.Name = "default"
	if err = queuecleanup.New().InspectEndedJob(context.Background(), store, wrongGroup, job); !errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("inspection from a different group was accepted: %v", err)
	}
	wrongSupervisor := legacy
	wrongSupervisor.Supervisor.Endpoint += ".other"
	if err = queuecleanup.New().InspectEndedJob(context.Background(), store, wrongSupervisor, job); !errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("inspection from a different supervisor was accepted: %v", err)
	}
}

func TestSupervisorMigrateDoesNotInitializeMissingRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	result := supervisorMigrate(root, Dependencies{}, statusfixture.MigrationResponse())
	if result.code != 0 || result.err != nil {
		t.Fatalf("missing root was not a read-only no-op: code=%d err=%v response=%+v", result.code, result.err, result.response.SupervisorControl)
	}
	control := result.response.SupervisorControl
	if control == nil || control.State != "not_initialized" || control.LegacyReachability != "not_present" || control.ActiveWork != "none" || control.NextAction != "none" {
		t.Fatalf("unexpected missing-root migration response: %+v", control)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing root was created by migration: %v", err)
	}
}

func TestSupervisorMigrateDoesNotCreateInspectionGroupWithoutLegacyJournal(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}

	result := supervisorMigrate(root, Dependencies{}, statusfixture.MigrationResponse())
	if result.code != 0 || result.err != nil {
		t.Fatalf("root without legacy journal was not a read-only no-op: code=%d err=%v response=%+v", result.code, result.err, result.response.SupervisorControl)
	}
	control := result.response.SupervisorControl
	if control == nil || control.State != "not_initialized" || control.LegacyReachability != "not_present" || control.ActiveWork != "none" || control.NextAction != "none" {
		t.Fatalf("unexpected no-journal migration response: %+v", control)
	}
	if _, err := os.Stat(filepath.Join(root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("migration created private supervisor state without a legacy journal: %v", err)
	}
}

func TestEnsureInspectionGroupHonorsBootstrapLockDeadline(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	client, _, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	locked := make(chan struct{})
	release := make(chan struct{})
	lockErr := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	finished := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		unblock()
		select {
		case <-finished:
		case <-time.After(hanglimit.Duration):
			t.Error("bootstrap lock holder did not join")
		}
	})
	go func() {
		defer close(finished)
		lockErr <- pueue.WithBootstrapLock(ctx, store.Root, func() error {
			close(locked)
			<-release
			return nil
		})
	}()
	select {
	case <-locked:
	case err := <-lockErr:
		t.Fatalf("bootstrap holder exited before lock: %v", err)
	case <-time.After(hanglimit.Duration):
		t.Fatal("bootstrap holder did not acquire lock")
	}
	err := supervisorgroup.EnsureInspectionGroup(store, client, 25*time.Millisecond)
	unblock()
	select {
	case lockResult := <-lockErr:
		if lockResult != nil {
			t.Fatalf("bootstrap lock holder failed: %v", lockResult)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("bootstrap lock holder did not return")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("bootstrap lock wait was not bounded: %v", err)
	}
}

func TestRebindContinuationSupervisorHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	saved := supervisorref.SupervisorRef{ConfigPath: supervisorroot.ConfigPath("/state")}
	_, err := supervisorcontinuation.RebindContinuation(ctx, "/state", saved, continuationSupervisorOptions(Dependencies{ResourceChecker: resourcecheck.Clear()}))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled continuation rebind was not bounded: %v", err)
	}
}

func TestRebindContinuationSupervisorUsesPublishedSuccessor(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	digest := strings.Repeat("a", 64)
	legacy := admissioncleanupfixture.ContinuationSupervisorRef(store.Root, digest, "unix:/legacy.sock")
	successor := admissioncleanupfixture.ContinuationSupervisorRef(store.Root, strings.Repeat("b", 64), "unix:/successor.sock")
	legacyGroup := grouprecord.GroupRequestRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		Supervisor:    legacy,
		Name:          (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group(),
		ParallelTasks: 1,
	}
	if group, err := inspectiongroup.OpenGroup(store, legacy); err != nil {
		t.Fatal(err)
	} else if err = group.Close(); err != nil {
		t.Fatal(err)
	}
	successorGroup := legacyGroup
	successorGroup.Supervisor = successor
	groupmigration.Publish(t, store, legacyGroup, successorGroup)

	got, err := supervisorcontinuation.RebindContinuation(context.Background(), store.Root, legacy, continuationSupervisorOptions(Dependencies{ResourceChecker: resourcecheck.Clear()}))
	if err != nil {
		t.Fatal(err)
	}
	if !supervisorref.SameSupervisorIdentity(got, successor) {
		t.Fatalf("continuation kept retired supervisor: got=%+v want=%+v", got, successor)
	}
}

func TestRebindContinuationSupervisorRejectsPrivateEndpointDriftWithoutInspectionJournal(t *testing.T) {
	store := rebindstore.New(t)
	current, logPath, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	clientPath := current.Binding().ClientExecutable
	daemonPath := filepath.Join(filepath.Dir(clientPath), "pueued")
	if err := os.WriteFile(daemonPath, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	privateBase := filepath.Dir(supervisorroot.ConfigPath(store.Root))
	config, err := json.Marshal(map[string]any{
		"shared": map[string]any{
			"pueue_directory":    filepath.Join(privateBase, "data"),
			"runtime_directory":  filepath.Join(privateBase, "run"),
			"unix_socket_path":   filepath.Join(privateBase, "run", "socket"),
			"alias_file":         filepath.Join(privateBase, "aliases"),
			"pid_path":           filepath.Join(privateBase, "run", "pid"),
			"shared_secret_path": filepath.Join(privateBase, "data", "secret"),
			"daemon_cert":        filepath.Join(privateBase, "data", "cert"),
			"daemon_key":         filepath.Join(privateBase, "data", "key"),
		},
		"daemon": map[string]any{"shell_command": []string{"/bin/sh", "-c", "{{ pueue_command_string }}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(supervisorroot.ConfigPath(store.Root), config, 0o600); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	options := pueue.Options{
		Environment: append(os.Environ(), "FAKE_LOG="+logPath, "FAKE_STATUS="+statusPath),
	}
	saved := current.Binding()
	saved.ConfigDigest = strings.Repeat("a", 64)
	saved.ResolvedConfigSHA256 = strings.Repeat("b", 64)

	_, err = supervisorcontinuation.RebindContinuation(context.Background(), store.Root, saved, continuationSupervisorOptions(Dependencies{
		ResourceChecker:             resourcecheck.Clear(),
		InitialSupervisorExecutable: clientPath,
		SupervisorOptions:           options,
	}))
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("continuation accepted private endpoint drift without a migration journal: %v", err)
	}
}

func assertPrivateCleanupSelectsOnlyProvenRows(t *testing.T, store *taskdir.Store, binding supervisorref.SupervisorRef, job queuestatus.Job) {
	t.Helper()
	cleanupJob := job
	activeLabel := "delegate:" + store.RootID + ":" + strings.Repeat("c", 32)
	unknownLabel := "delegate:" + store.RootID + ":" + strings.Repeat("d", 32)
	candidates := []queuestatus.Job{
		cleanupJob,
		{ID: 8, Label: &activeLabel, State: queueprotocol.StateRunning, Group: "default"},
		{ID: 9, Label: &unknownLabel, State: queueprotocol.StateEnded, Succeeded: true, Group: "default"},
	}
	plan, cleanupErr := queuecleanup.AuthorizeSuccessful(context.Background(), store.Root, binding, candidates)
	if cleanupErr != nil || len(plan.RemoveIDs) != 1 || plan.RemoveIDs[0] != job.ID || plan.Settling {
		t.Fatalf("unrelated active/incomplete tasks blocked exact cleanup: plan=%+v err=%v", plan, cleanupErr)
	}

	duplicate := cleanupJob
	duplicate.ID = 10
	plan, cleanupErr = queuecleanup.AuthorizeSuccessful(context.Background(), store.Root, binding, append(candidates, duplicate))
	if cleanupErr != nil || len(plan.RemoveIDs) != 0 || plan.Settling {
		t.Fatalf("duplicate label was authorized: plan=%+v err=%v", plan, cleanupErr)
	}
}
