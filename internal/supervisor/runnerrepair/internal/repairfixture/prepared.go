package repairfixture

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// NewTask creates a queued-runner task whose metadata records
// ownership; an empty ownership is the legacy form that predates it.
func NewTask(t *testing.T, store *taskdir.Store, runner, ownership string) (*taskdir.TaskDir, *taskspec.TaskRecord, *taskmeta.MetaRecord) {
	t.Helper()
	digest := taskdigest.ComputeSHA256([]byte("runner migration test"))
	return NewTaskFor(t, store, runner, ownership, supervisorref.SupervisorRef{
		ClientExecutable: "/tmp/pueue", ClientSHA256: digest, ResolvedConfigSHA256: digest,
		ConfigPath: supervisorroot.ConfigPath(store.Root), ConfigDigest: digest,
		Endpoint: "unix:" + filepath.Join(store.Root, ".supervisor", "run", "pueue.sock"), ObservedVersion: pueuefixture.FixtureVersion,
	})
}

// NewTaskFor creates a prepared task bound to supervisor.
func NewTaskFor(t *testing.T, store *taskdir.Store, runner, ownership string, supervisor supervisorref.SupervisorRef) (*taskdir.TaskDir, *taskspec.TaskRecord, *taskmeta.MetaRecord) {
	t.Helper()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("legacy task")
	requested := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	digest := taskdigest.ComputeSHA256([]byte("runner migration test"))
	req := &taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: strings.Repeat("e", 32),
		Provider: "fixture:test", Mode: "read-only", CanonicalCwd: cwd, RequestedConfig: requested,
		BudgetNanos: int64(time.Minute), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief)),
	}
	meta := &taskmeta.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: req.TaskID,
		RequestedConfig: requested, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest},
		Containment: "fixture-only", Approval: "never", ProviderExecutable: "/tmp/fixture-provider", ProviderVersion: "fixture-v1",
		RunnerExecutable: runner, RunnerOwnership: ownership, Environment: []string{"HOME=" + fixturepaths.CanonicalTempDir(t)},
		PublisherBuild: "runner-migration-test", PublisherVersion: "runner-migration-test", Predicate: predicateref.FixturePredicateRef(),
		SupervisorConfig: supervisor,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339Nano),
	}
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	return td, req, meta
}
