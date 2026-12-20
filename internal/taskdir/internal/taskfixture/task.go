package taskfixture

import (
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func ID(t testing.TB) string {
	t.Helper()
	id, err := randomid.NewTaskID()
	testassert.Must(t, err)
	return id
}

func Input(t testing.TB, rootID string) (*taskspec.TaskRecord, *taskmeta.MetaRecord, []byte) {
	t.Helper()
	id := ID(t)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	testassert.Must(t, err)
	brief := []byte("hello brief")
	config := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	req := &taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: rootID, TaskID: id, Provider: "fixture:test", Mode: "read-only", CanonicalCwd: cwd, BudgetNanos: int64(time.Minute), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief)), RequestedConfig: config}
	meta := &taskmeta.MetaRecord{SchemaVersion: task.SchemaVersion, RootID: rootID, TaskID: id, Predicate: predicateref.FixturePredicateRef(), RequestedConfig: config, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("effective"))}, Containment: "fixture-only", Approval: "never", ProviderExecutable: "/fake/provider", ProviderVersion: "fixture-v1", PublisherVersion: "test", PublisherBuild: "test-build", SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: "/fake/pueue.yml", ConfigDigest: taskdigest.ComputeSHA256([]byte("pueue")), Endpoint: "/fake/socket", ObservedVersion: "fixture-v1"}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	return req, meta, brief
}

type createTask[T io.Closer] func(string, *taskspec.TaskRecord, []byte, *taskmeta.MetaRecord) (T, error)

func Prepared[T io.Closer](t *testing.T, rootID string, create createTask[T]) T {
	t.Helper()
	req, meta, brief := Input(t, rootID)
	td, err := create(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	return td
}

func Supervised[T io.Closer](t *testing.T, rootID string, create createTask[T]) T {
	t.Helper()
	req, meta, brief := Input(t, rootID)
	meta.SupervisorConfig.ClientExecutable = "/fake/pueue"
	meta.SupervisorConfig.ClientSHA256 = taskdigest.ComputeSHA256([]byte("client"))
	meta.SupervisorConfig.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("resolved"))
	td, err := create(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	return td
}
