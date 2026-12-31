package runfixture

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	launchplan "github.com/hishamkaram/delegation-layer/internal/execution/plan"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func Task(t *testing.T, mode string, faults ...taskdir.FaultInjector) (*taskdir.TaskDir, *taskdir.StartPermit, launchplan.Plan, []byte) {
	t.Helper()
	return WithPlan(t, mode, nil, faults...)
}

func WithPlan(t *testing.T, mode string, configure func(*taskmeta.MetaRecord, *launchplan.Plan), faults ...taskdir.FaultInjector) (*taskdir.TaskDir, *taskdir.StartPermit, launchplan.Plan, []byte) {
	t.Helper()
	s, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	Require(t, err)
	t.Cleanup(func() { Require(t, s.Close()) })
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	Require(t, err)
	exe, err := os.Executable()
	Require(t, err)
	exe, err = filepath.EvalSymlinks(exe)
	Require(t, err)
	id, err := randomid.NewTaskID()
	Require(t, err)
	brief := []byte("  literal '$HOME' $(inert) \"Ω\"\nsecond line\n\n")
	config := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	req := &taskspec.TaskRecord{SchemaVersion: 1, RootID: s.RootID, TaskID: id, Provider: "fixture:test", Mode: "read-only", CanonicalCwd: cwd, RequestedConfig: config, BudgetNanos: int64(time.Minute), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief))}
	meta := &taskmeta.MetaRecord{SchemaVersion: 1, RootID: s.RootID, TaskID: id, RequestedConfig: config, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("execution-test"))}, Containment: "fixture-only", Approval: "never", ProviderExecutable: exe, ProviderVersion: "fixture-v1", PublisherBuild: "test-build", PublisherVersion: "test", Predicate: predicateref.FixturePredicateRef(), SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: "/fake/pueue.yml", ConfigDigest: taskdigest.ComputeSHA256([]byte("pueue")), Endpoint: "/fake/socket", ObservedVersion: "fixture-v1"}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	plan := launchplan.Plan{Executable: exe, Arguments: []string{"-test.run=^TestExecutionHelper$"}, Directory: cwd, Environment: append(os.Environ(), "DELEGATE_EXECUTION_HELPER="+mode), Predicate: predicateref.FixturePredicateRef()}
	if configure != nil {
		configure(meta, &plan)
		req.RequestedConfig = meta.RequestedConfig
		budget, budgetErr := time.ParseDuration(req.RequestedConfig.Budget)
		Require(t, budgetErr)
		req.BudgetNanos = int64(budget)
	}
	td, err := s.CreateTask(id, req, brief, meta)
	Require(t, err)
	t.Cleanup(func() { Require(t, td.Close()) })
	permit, err := td.PrepareStart(0)
	Require(t, err)
	if len(faults) > 0 {
		s.SetFaultInjector(faults[0])
	}
	return td, permit, plan, brief
}

func AssertSuccess(t *testing.T, r outcome.Result) {
	t.Helper()
	Require(t, errors.Join(r.Error, r.CleanupError, r.ReceiptError, r.StopError))
	if r.Outcome == nil || r.Outcome.Verdict != task.VerdictCommitted {
		t.Fatalf("missing committed outcome: %+v", r)
	}
}

func Payload(t *testing.T, td *taskdir.TaskDir, out *taskoutcome.OutcomeRecord) []byte {
	t.Helper()
	r, err := td.OpenPayload(out)
	Require(t, err)
	b, err := io.ReadAll(r)
	Require(t, errors.Join(err, r.Close()))
	return b
}
