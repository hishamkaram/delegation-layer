package ccrpredecessor

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/continuationidentity"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/successorhistory"
	"github.com/hishamkaram/delegation-layer/internal/config"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func WithPredicate(t *testing.T, fixture successorhistory.State, workspace, ccrHome string, predicate predicateref.PredicateRef) *taskspec.TaskRecord {
	t.Helper()
	predecessor := &taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32),
		Provider: ccrcontract.Provider, Mode: config.ModeReadOnly, CanonicalCwd: workspace,
		RequestedConfig: taskrequest.TaskConfig{Model: "recorded-v3-alias", Permission: config.ModeReadOnly, Budget: "1m0s"}, BudgetNanos: int64(time.Minute),
	}
	meta := &metarecord.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: predecessor.RootID, TaskID: predecessor.TaskID,
		RequestedConfig: predecessor.RequestedConfig,
		EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("ccr continuation fixture"))},
		Containment:     "fixture-only", Approval: "never",
		ProviderExecutable: filepath.Join(ccrHome, "ccr"), ProviderVersion: "fixture-v1",
		RunnerExecutable: "/task/delegate-run", RunnerOwnership: metarecord.RunnerOwnershipManaged,
		PublisherBuild: "fixture-build", PublisherVersion: "fixture-v1",
		Predicate: predicate, Environment: []string{"HOME=" + ccrHome, "PATH=" + ccrHome}, EnvironmentRecorded: true,
		SupervisorConfig: fixture.Binding("A"), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	brief := []byte("continue this CCR session")
	predecessor.BriefSHA256 = taskdigest.ComputeSHA256(brief)
	predecessor.BriefLength = int64(len(brief))
	td, err := fixture.Store.CreateTask(predecessor.TaskID, predecessor, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := continuationidentity.Record(t, td, ccrcontract.Provider, "recorded-session"); writeErr != nil {
		t.Fatal(writeErr)
	}
	if err = td.Close(); err != nil {
		t.Fatal(err)
	}
	return predecessor
}

func Compatibility(t *testing.T, fixture successorhistory.State, supervisor supervisorref.SupervisorRef) *taskspec.TaskRecord {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	brief := []byte("continue this exact CCR session")
	requested := taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m0s", Model: "litellm-glm-5-2"}
	digest := taskdigest.ComputeSHA256([]byte("continuation compatibility"))
	request := &taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: fixture.Store.RootID, TaskID: id,
		Provider: ccrcontract.Provider, Mode: config.ModeReadOnly, CanonicalCwd: workspace,
		RequestedConfig: requested, BudgetNanos: int64(time.Minute),
		BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief)),
	}
	meta := &metarecord.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: fixture.Store.RootID, TaskID: id,
		RequestedConfig: requested,
		EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest},
		Containment:     "fixture-only", Approval: "never",
		ProviderExecutable: filepath.Join(fixture.Store.Root, "ccr"), ProviderVersion: "fixture-v1",
		RunnerExecutable: filepath.Join(fixture.Store.Root, "delegate-run"), RunnerOwnership: metarecord.RunnerOwnershipManaged,
		PublisherBuild: "fixture-build", PublisherVersion: "fixture-v1",
		Environment: []string{"HOME=" + filepath.Join(fixture.Store.Root, "home")}, EnvironmentRecorded: true,
		Predicate: ccrcontract.Reference(config.ModeReadOnly), SupervisorConfig: supervisor,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	td, err := fixture.Store.CreateTask(id, request, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := continuationidentity.Record(t, td, request.Provider, "ccr-continuation-session"); writeErr != nil {
		t.Fatal(writeErr)
	}
	if err = td.Close(); err != nil {
		t.Fatal(err)
	}
	return request
}
