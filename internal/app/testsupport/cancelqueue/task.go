package cancelqueue

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/cancelqueue/internal/queuedstatus"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func (fixture Fixture) CreateTask(t *testing.T) string {
	t.Helper()
	store, err := taskdir.InitStore(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	var td *taskdir.TaskDir
	defer fixture.track(t, func() error {
		if td != nil {
			// The task owns any admission lease, including an unconsumed permit.
			if closeErr := td.Close(); closeErr != nil {
				return closeErr
			}
		}
		return store.Close()
	})()
	runner := applaunch.Executable(t)
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	taskID := strings.Repeat("f", 32)
	brief := []byte("cancel should reach the supervisor even if queue repair is not available")
	digest := taskdigest.ComputeSHA256([]byte("cancel test"))
	requested := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	req := &taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: taskID,
		Provider: "fixture:test", Mode: "read-only", CanonicalCwd: workspace,
		RequestedConfig: requested, BudgetNanos: int64(time.Minute),
		BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief)),
	}
	meta := &metarecord.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: taskID,
		RequestedConfig: requested,
		EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest},
		Containment:     "fixture-only", Approval: "never", ProviderExecutable: "/tmp/app-provider",
		ProviderVersion: "fixture-v2", PublisherBuild: "app-test", PublisherVersion: "app-test",
		Predicate: predicateref.FixturePredicateRef(), SupervisorConfig: fixture.supervisor.Binding(),
		RunnerExecutable: runner, RunnerOwnership: metarecord.RunnerOwnershipManaged,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	td, err = store.CreateTask(taskID, req, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	submissionPermit, err := td.PrepareSubmission(fixture.supervisor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = submissionPermit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = submissionPermit.Release(); err != nil {
		t.Fatal(err)
	}
	submission, err := td.ReadSubmission()
	if err != nil {
		t.Fatal(err)
	}
	queuedstatus.Write(t, fixture.statusPath, submission.Label, workspace)
	targetID := int64(7)
	observation, err := fixture.supervisor.Reconcile(context.Background(), queueprotocol.Identity{
		RootID: submission.RootID, TaskID: submission.TaskID,
		SpecSHA256: submission.SpecSHA256, MetaSHA256: submission.MetaSHA256,
		NumericTaskID: &targetID,
	})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := observation.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = td.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
	return taskID
}
