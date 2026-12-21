package pueue

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type taskFixture struct {
	store   *taskdir.Store
	taskDir *taskdir.TaskDir
}

func newTaskFixture(t *testing.T, binding supervisorref.SupervisorRef) *taskFixture {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("hello brief")
	requested := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	req := &taskspec.TaskRecord{
		SchemaVersion:   task.SchemaVersion,
		RootID:          store.RootID,
		TaskID:          taskID,
		Provider:        "fixture:test",
		Mode:            "read-only",
		CanonicalCwd:    workspace,
		RequestedConfig: requested,
		BudgetNanos:     int64(time.Minute),
		BriefSHA256:     taskdigest.ComputeSHA256(brief),
		BriefLength:     int64(len(brief)),
	}
	meta := &taskmeta.MetaRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             store.RootID,
		TaskID:             taskID,
		RequestedConfig:    requested,
		EffectiveConfig:    effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("effective"))},
		Containment:        "fixture-only",
		Approval:           "never",
		ProviderExecutable: binding.ClientExecutable,
		ProviderVersion:    "fixture-v1",
		PublisherBuild:     "test-build",
		PublisherVersion:   "test",
		Predicate:          predicateref.FixturePredicateRef(),
		SupervisorConfig:   binding,
		CreatedAt:          time.Now().UTC().Format(time.RFC3339Nano),
	}
	taskDir, err := store.CreateTask(taskID, req, brief, meta)
	if err != nil {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal(err)
	}
	fixture := &taskFixture{store: store, taskDir: taskDir}
	t.Cleanup(func() {
		if err := taskDir.Close(); err != nil {
			t.Error(err)
		}
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return fixture
}

func identityFromRecord(record *tasksubmit.SubmitRecord) protocol.Identity {
	return protocol.Identity{RootID: record.RootID, TaskID: record.TaskID, SpecSHA256: record.SpecSHA256, MetaSHA256: record.MetaSHA256}
}

func createSubmission(t *testing.T, fixture *taskFixture, binding supervisorref.SupervisorRef) *tasksubmit.SubmitRecord {
	t.Helper()
	permit, err := fixture.taskDir.PrepareSubmission(binding)
	if err != nil {
		t.Fatal(err)
	}
	record, err := permit.Record()
	if err != nil {
		t.Fatal(err)
	}
	if err := permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err := permit.Release(); err != nil {
		t.Fatal(err)
	}
	return record
}

func createStopPermit(t *testing.T, fixture *taskFixture) *taskdir.StopPermit {
	t.Helper()
	requestID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	permit, err := fixture.taskDir.PrepareStop(requestID, "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return permit
}
